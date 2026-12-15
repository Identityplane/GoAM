# Login flow administration

From the repository root, run the HTTP integration demo against its isolated test realm.

```sh
go test -count=1 -v ./test/integration/admin_api -run '^TestFlowAPI_E2E$'
```

The subtests create a record, read it back, update it, delete it, and confirm that a subsequent GET returns HTTP 404.
