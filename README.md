# Errors

An extension for [Servera](https://github.com/servera-build/servera), for whoever deploys: it finds the errors in your
logs that are **new since the last deploy**. It reads what your services write already, so there is nothing to add to
them.

- **It may** see the services of the projects you choose, read their logs without the values of your secrets, and put
  lines into **What Needs You**. It changes nothing.
- **It keeps** the errors it found, with their traces and the lines just before, in one volume on your server.
- **Nothing leaves your installation.** It talks to your Servera and to nobody else.

It knows the stack traces of JavaScript, Python, Go, PHP, Java, Kotlin, Ruby and .NET, and counts the same error as
one, however often it happens. For each it shows the first trace, what was logged just before, and the deployment it
began with.

## Install

In Servera, open **Settings → Extensions**. Where it is not listed under **Reviewed by Servera**, press **Install from an
Address…**:

```
https://github.com/servera-build/extension-errors/blob/main/extension.compose.yaml
```

It runs on amd64 and arm64.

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
apps print about people, and so may this file.

Servera backs the volume up with those of your apps, to where you keep your backups. Remove the extension, and the file
goes a week later.

After 100,000 lines with 10,000 traces of 5,000 different errors it used 33 MB (macOS, `make measure`).

## Develop

`make test` runs everything against a Servera made for tests, with its limits and its real rules for pages.
`make image-test` does so with the image, on Linux.

To run it here against your own Servera, sign in to the dashboard as an administrator and ask for a token in the
browser's console. It works for 30 days:

```js
await (await fetch('/api/v1/extensions/development', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ compose: `<extension.compose.yaml>`, projects: ['<id of a project>'] }),
})).json()
```

```bash
export SERVERA_EXTENSION_URL=<url> SERVERA_EXTENSION_TOKEN=<token>
make dev
```

| | |
| --- | --- |
| [`internal/servera`](internal/servera/client.go) | All that is needed to talk to Servera. Copy it into an extension of your own |
| [`internal/page`](internal/page/page.go) | What a page can say |
| [`internal/trace`](internal/trace) | Lines to errors |
| [`internal/app`](internal/app) | What is remembered, shown and when |
| [`internal/servera/fake_test.go`](internal/servera/fake_test.go) | The Servera for tests |

The contract is [in Servera's repository](https://github.com/servera-build/servera/blob/main/docs/architecture/extensions.md).
A tag `vX.Y.Z` publishes the image that [`extension.compose.yaml`](extension.compose.yaml) names, once.

[Apache-2.0](LICENSE). Found a hole? [Tell us in private](https://github.com/servera-build/servera/blob/main/SECURITY.md).
