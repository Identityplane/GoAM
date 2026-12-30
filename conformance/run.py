"""Run the OpenID Foundation Basic OP plan against the local GoAM fixture."""
import argparse
import base64
import collections
import json
import socket
import ssl
import sys
import time
import urllib.parse
import urllib.request

from playwright.sync_api import sync_playwright, Error as BrowserError

SUITE = "https://goam.localhost:8443"
PROVIDER = "https://provider.goam.localhost:8443"
PLAN = "oidcc-basic-certification-test-plan"
VARIANTS = {"server_metadata": "discovery", "client_registration": "static_client"}
# Only the local suite API uses this context. Its dev image ships a self-signed cert.
TLS = ssl._create_unverified_context()


def api(path, params=None, config=None):
    url = SUITE + "/api/" + path
    data = None
    if params is not None:
        url += "?" + urllib.parse.urlencode(params)
        data = json.dumps(config).encode() if config else b""
    req = urllib.request.Request(url, data, {"Content-Type": "application/json"})
    with urllib.request.urlopen(req, context=TLS, timeout=20) as response:
        return json.load(response)


def visit(page, request):
    url = request["url"]
    if not url.startswith((PROVIDER + "/", SUITE + "/")):
        raise ValueError("Unexpected browser destination")
    if request.get("method", "GET") == "POST":
        page.set_content("<form method='post'></form>")
        page.evaluate("""url => {
            const target = new URL(url);
            const form = document.forms[0];
            form.action = target.origin + target.pathname;
            for (const [name, value] of target.searchParams) {
                const field = document.createElement('input');
                field.name = name;
                field.value = value;
                form.appendChild(field);
            }
            form.submit();
        }""", url)
    else:
        page.goto(url, wait_until="domcontentloaded", timeout=15000)


def upload(test_id, slot, screenshot):
    url = SUITE + "/api/log/" + test_id + "/images/" + slot["upload"]
    data = b"data:image/png;base64," + base64.b64encode(screenshot)
    req = urllib.request.Request(url, data, {"Content-Type": "text/plain"})
    with urllib.request.urlopen(req, context=TLS, timeout=15) as response:
        response.read()


def drive(browser, test_id, timeout):
    context = browser.new_context(ignore_https_errors=True, service_workers="block")
    context.route("**/*", lambda route: route.continue_() if
                  route.request.url.startswith((PROVIDER + "/", SUITE + "/")) else route.abort())
    page = context.new_page()
    seen = set()
    uploaded = set()
    second_login = None
    last_visit = time.monotonic()
    deadline = time.monotonic() + timeout
    try:
        while time.monotonic() < deadline:
            info = api("info/" + test_id)
            if info["status"] in ("FINISHED", "INTERRUPTED"):
                return info.get("result") or info["status"]
            if info["status"] == "WAITING":
                state = api("runner/" + test_id)["browser"]
                for req in state["urlsWithMethod"]:
                    if req["url"] not in seen:
                        seen.add(req["url"])
                        visit(page, req)
                        last_visit = time.monotonic()
                        break
                field = page.get_by_placeholder("Username or Email")
                if page.url.startswith(PROVIDER + "/") and field.is_visible():
                    if len(seen) == 2:
                        second_login = page.screenshot()
                    field.fill("goam-conformance", timeout=3000)
                    page.get_by_role("button", name="Continue", exact=True).click(timeout=3000)
                if state.get("uploadsRequired"):
                    for slot in api("log/" + test_id + "/images"):
                        if not slot.get("upload") or slot["upload"] in uploaded:
                            continue
                        if slot["src"] == "ExpectSecondLoginPage" and second_login:
                            upload(test_id, slot, second_login)
                        elif slot["src"] == "ExpectRedirectUriErrorPage" and (
                            page.url.startswith(PROVIDER + "/") and
                            "invalid redirect uri" in page.locator("body").inner_text().lower()
                        ):
                            upload(test_id, slot, page.screenshot())
                        elif time.monotonic() - last_visit > 12:
                            print("  Missing evidence:", slot["src"], "at",
                                  urllib.parse.urlsplit(page.url).path)
                            return "MANUAL"
                        else:
                            continue
                        uploaded.add(slot["upload"])
            page.wait_for_timeout(400)
        print("  Timed out at", urllib.parse.urlsplit(page.url).path, info["status"])
        return "TIMEOUT"
    finally:
        context.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--module", help="Run only this Basic OP module")
    parser.add_argument("--timeout", type=int, default=75, help="Seconds per module")
    args = parser.parse_args()
    with open("/testplan.json") as f:
        config = json.load(f)
    if config["server"]["discoveryUrl"] != PROVIDER + "/oidcconformancetest/customers/oauth2/.well-known/openid-configuration":
        parser.error("Expected the OrbStack test tenant")
    for attempt in range(60):
        try:
            api("plan?length=1")
            break
        except OSError:
            if attempt == 59:
                raise
            time.sleep(1)
    plan = api("plan", {"planName": PLAN, "variant": json.dumps(VARIANTS)}, config)
    print(SUITE + "/plan-detail.html?plan=" + plan["id"])
    modules = [m for m in plan["modules"] if not args.module or m["testModule"] == args.module]
    if not modules:
        parser.error("Unknown Basic OP module")
    counts = collections.Counter()
    with sync_playwright() as pw:
        # Chromium otherwise forces *.localhost to the browser container's loopback.
        proxy_ip = socket.gethostbyname("nginx")
        browser = pw.chromium.launch(args=[
            f"--host-resolver-rules=MAP goam.localhost {proxy_ip}, MAP provider.goam.localhost {proxy_ip}"
        ])
        for i, module in enumerate(modules, 1):
            name = module["testModule"]
            test = api("runner", {"plan": plan["id"], "test": name,
                                  "variant": json.dumps(module["variant"])})
            test_id = test["id"]
            print(f"{i}/{len(modules)} {name} {test_id}", flush=True)
            try:
                result = drive(browser, test_id, args.timeout)
            except (BrowserError, OSError) as exc:
                print("  Runner error:", type(exc).__name__)
                result = "ERROR"
            if result in ("TIMEOUT", "ERROR", "MANUAL"):
                # Stop a pending test before the next module reuses the callback alias.
                info = api("info/" + test_id)
                if info["status"] not in ("FINISHED", "INTERRUPTED"):
                    request = urllib.request.Request(SUITE + "/api/runner/" + test_id, method="DELETE")
                    with urllib.request.urlopen(request, context=TLS, timeout=10):
                        pass
                    info = api("info/" + test_id)
                result = info.get("result") or result
            counts[result] += 1
            print(" ", result)
            if result in ("FAILED", "WARNING", "INTERRUPTED"):
                print(" ", sorted({item.get("src") for item in api("log/" + test_id)
                                  if item.get("result") in ("FAILURE", "WARNING")}))
        browser.close()
    print(json.dumps(counts, sort_keys=True))
    return int(any(k not in ("PASSED", "WARNING", "SKIPPED", "REVIEW") for k in counts))


if __name__ == "__main__":
    sys.exit(main())
