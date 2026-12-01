# Web UI

React + TypeScript, Mantine components and TanStack Query. The Go server serves the
production bundle at `/` and `/ui/`; `/legacy/` temporarily keeps the previous UI
for comparison. Authentication, CSRF and all application APIs remain in Go.

## Build and test

Use Node.js 24+ and the Go version from `go.mod`:

```sh
make build                 # npm ci, frontend build, embedded Go executable
make test-webui test-react # old pure-model tests and React integration tests
make check                 # Go tests and vet
```

`internal/webui/react/` is generated and committed so a Go-only checkout can be
tested and compiled. Never edit it directly. Rebuild it after changing `web/src`;
Docker and CI rebuild from the lockfile. Production does not run Node.js.

For development, start a local Go instance on `127.0.0.1:18080`, then run
`npm ci --prefix web` and `npm run dev --prefix web`. Vite proxies local API and
authentication routes. Use a disposable local configuration with mock Telegram;
never point development mutations at production.

## State and layout

Query keys include the complete scope and filters; requests are abortable. Polls
update React components rather than replacing the page. Selection, filters and
pagination survive navigation within the running application. A hard browser
reload starts a new session of UI state. Form drafts are snapshots with their
original concurrency version; refresh does not overwrite them. Unsaved forms
ask before dismissal. Mutations are never retried automatically.

Conversation history preserves its visible message anchor on updates and follows
new content only at the bottom. Histories remain isolated by bot. Virtual files
use a memoized Mantine tree: rebuilding tree data on each controller update causes
a render loop. Keep data stable unless folders, scope or filters actually change.

Use Mantine components and responsive props first; keep custom CSS limited to
product layouts (history, file preview and mobile record cards). The HTML response
provides a fresh CSP nonce for Mantine style elements without allowing inline
scripts or eval.
