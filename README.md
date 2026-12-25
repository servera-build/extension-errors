# Errors

An extension for [Servera](https://github.com/servera-build/servera) that finds the errors in your logs that are
**new since the last deploy**. It reads the logs your services write already: there is nothing to add to them.

It finds error lines and the stack traces of JavaScript, Python, Go, PHP, Java, Kotlin, Ruby and .NET, and counts
the same error as one, however often it happens. For each it keeps the first trace, what was logged just before, and
the deployment it began with.

## Install

In Servera, **Settings → Extensions → Install from an Address**:

```
https://github.com/servera-build/extension-errors/blob/main/extension.compose.yaml
```

It asks to see your services, read their logs and notify you, for the projects that you choose.

## What it says

- **New** is an error that was first seen in the deployment that is live now, or in a later one that never went
  live. One that was there before is not called new: not after the next deployment, and not when its line moved.
- **The first hour it learns**, from the logs that Servera still has too, and calls nothing new. It does the same for
  a service that is older than its first sight of it.
- **Resolve** takes an error off the list. It comes back, and says so, when a later deployment has it.
- **Ignore** takes it off for good; **Ignored** at the end of the page leads back to it.
- **What Needs You** gets one line for each service and deployment with new errors. It goes when they are resolved,
  or when a later deployment was quiet for an hour.

An error is the same when its kind, its message and the first place in your own code are. Numbers, ids, addresses,
times and what stands in quotes are left out of the message, line numbers out of the place.

## What it keeps

One file in its volume, `/data/errors.json`: at most 2,000 errors, each for 30 days after it was last seen, with
counts, and the traces of the 98 that have a page. Of 50,000 more it keeps that they existed. Logs may hold what your
apps print about people; it sends nothing anywhere but to your Servera.

After 100,000 lines with 10,000 traces of 5,000 different errors it used 33 MB (macOS, `make measure`).

## Develop

```bash
export SERVERA_EXTENSION_URL=https://<your dashboard>/api/ext/v1
export SERVERA_EXTENSION_TOKEN=srvx_…
make dev
make test
```

| | |
| --- | --- |
| [`internal/servera`](internal/servera/client.go) | All that is needed to talk to Servera. Copy it into an extension of your own |
| [`internal/page`](internal/page/page.go) | What a page can say |
| [`internal/trace`](internal/trace) | Lines to errors |
| [`internal/app`](internal/app) | What is remembered, shown and when |
| [`internal/servera/fake_test.go`](internal/servera/fake_test.go) | A Servera for tests, with its limits and the real rules for pages |

The contract is [in Servera's repository](https://github.com/servera-build/servera/blob/main/docs/architecture/extensions.md).

[Apache-2.0](LICENSE)
