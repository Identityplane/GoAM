"""Run the OpenID Foundation Basic OP or RP plan against the local GoAM fixture."""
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
RP = "https://rp.goam.localhost:8443"
RP_REALM = RP + "/oidcconformancetest/customers"
RP_FLOW = RP_REALM + "/authui/basic-rp"
RP_PLAN = "oidcc-client-basic-certification-test-plan"
RP_VARIANTS = {"client_registration": "static_client", "request_type": "plain_http_request"}
# The provider cannot observe what the RP does after receiving UserInfo.
# Check the callback independently, including when the suite allows a skip.
RP_REJECTIONS = {
    "oidcc-client-test-invalid-iss",
    "oidcc-client-test-missing-sub",
    "oidcc-client-test-invalid-aud",
    "oidcc-client-test-missing-iat",
    "oidcc-client-test-idtoken-sig-none",
    "oidcc-client-test-invalid-sig-rs256",
    "oidcc-client-test-userinfo-invalid-sub",
    "oidcc-client-test-nonce-invalid",
}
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


def browser_context(browser, origin):
    context = browser.new_context(ignore_https_errors=True, service_workers="block")
    context.route("**/*", lambda route: route.continue_() if
                  route.request.url.startswith((origin + "/", SUITE + "/")) else route.abort())
    return context


def drive_op(browser, test_id, timeout):
    context = browser_context(browser, PROVIDER)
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


def drive_rp(browser, test_id, timeout):
    context = browser_context(browser, RP)
    page = context.new_page()
    started = False
    accepted = None
    deadline = time.monotonic() + timeout
    try:
        while time.monotonic() < deadline:
            info = api("info/" + test_id)
            if info["status"] in ("FINISHED", "INTERRUPTED"):
                return info.get("result") or info["status"], accepted
            if not started and info["status"] == "WAITING":
                issuer = api("runner/" + test_id)["exposed"]["issuer"]
                if issuer != SUITE + "/test/a/goam-rp/":
                    raise ValueError("Unexpected RP test issuer")
                started = True
                # The suite can finish at UserInfo, before GoAM has decided whether
                # to accept the identity. Record the actual RP decision separately.
                with page.expect_response(
                    lambda r: r.request.method == "POST" and
                    r.url == RP_REALM + "/api/v1/basic-rp",
                    timeout=min(timeout, 20) * 1000,
                ) as callback:
                    page.goto(RP_FLOW, wait_until="domcontentloaded", timeout=15000)
                accepted = callback.value.json().get("result", {}).get("success")
                print("  GoAM login:", {True: "accepted", False: "rejected"}.get(
                    accepted, "undetermined"))
            page.wait_for_timeout(400)
        print("  Timed out at", urllib.parse.urlsplit(page.url).path)
        return "TIMEOUT", accepted
    finally:
        context.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--rp", action="store_true", help="Test GoAM as the relying party")
    parser.add_argument("--module", help="Run only this module")
    parser.add_argument("--timeout", type=int, default=75, help="Seconds per module")
    args = parser.parse_args()
    with open("/rp-testplan.json" if args.rp else "/testplan.json") as f:
        config = json.load(f)
    if args.rp:
        plan_name, variants = RP_PLAN, RP_VARIANTS
        if config["client"]["redirect_uri"] != RP_FLOW + "/callback" or config["alias"] != "goam-rp":
            parser.error("Expected the OrbStack RP fixture")
    else:
        plan_name, variants = PLAN, VARIANTS
        discovery = PROVIDER + "/oidcconformancetest/customers/oauth2/.well-known/openid-configuration"
        if config["server"]["discoveryUrl"] != discovery:
            parser.error("Expected the OrbStack test tenant")
    for attempt in range(60):
        try:
            api("plan?length=1")
            if args.rp:
                with urllib.request.urlopen(RP_REALM + "/api/v1/", context=TLS, timeout=5) as resp:
                    if not any(f["route"] == "basic-rp" for f in json.load(resp)["flows"]):
                        parser.error("Missing the Basic RP flow")
            break
        except OSError:
            if attempt == 59:
                raise
            time.sleep(1)
    plan = api("plan", {"planName": plan_name, "variant": json.dumps(variants)}, config)
    print(SUITE + "/plan-detail.html?plan=" + plan["id"])
    modules = [m for m in plan["modules"] if not args.module or m["testModule"] == args.module]
    if not modules:
        parser.error("Unknown module in " + plan_name)
    counts = collections.Counter()
    unexpected_logins = []
    with sync_playwright() as pw:
        # Chromium otherwise forces *.localhost to the browser container's loopback.
        proxy_ip = socket.gethostbyname("nginx")
        browser = pw.chromium.launch(args=[
            f"--host-resolver-rules=MAP goam.localhost {proxy_ip}, "
            f"MAP provider.goam.localhost {proxy_ip}, MAP rp.goam.localhost {proxy_ip}"
        ])
        for i, module in enumerate(modules, 1):
            name = module["testModule"]
            test = api("runner", {"plan": plan["id"], "test": name,
                                  "variant": json.dumps(module["variant"])})
            test_id = test["id"]
            print(f"{i}/{len(modules)} {name} {test_id}", flush=True)
            accepted = None
            try:
                if args.rp:
                    result, accepted = drive_rp(browser, test_id, args.timeout)
                else:
                    result = drive_op(browser, test_id, args.timeout)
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
            if args.rp and accepted is not (name not in RP_REJECTIONS):
                unexpected_logins.append(name)
            counts[result] += 1
            print(" ", result)
            if result in ("FAILED", "WARNING", "INTERRUPTED"):
                print(" ", sorted({item.get("src") for item in api("log/" + test_id)
                                  if item.get("result") in ("FAILURE", "WARNING")}))
        browser.close()
    print(json.dumps(counts, sort_keys=True))
    if unexpected_logins:
        print("Unexpected or missing GoAM login decisions:", ", ".join(unexpected_logins))
        return 1
    return int(any(k not in ("PASSED", "WARNING", "SKIPPED", "REVIEW") for k in counts))


if __name__ == "__main__":
    sys.exit(main())
