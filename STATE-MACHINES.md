# Application state machines

Scope: the library packages, the runnable example, and the browser navigation code in `render/base.html`. `net/http`, `html/template`, and Windows service-manager behavior are described only where their contracts create an application transition. The tables record the transitions implemented here, including retry and concurrent-call behavior.

## 1. Server and service lifecycle

Evidence: `httpserver/run_unix.go`, `httpserver/run_windows.go`, `httpserver/run_other.go`, `httpserver/server.go`, `httpserver/httpserver_test.go`, and `httpserver/run_windows_test.go`.

### States and invariants

- **Not listening**: no listener is owned by `Server.Serve`.
- **Listening**: `Serve` owns the listener and accepts connections; Windows reports `svc.Running` only after `net.Listen` succeeds and `Serve` starts.
- **Stop pending**: shutdown has started, new accepts stop, and existing HTTP requests may drain until the deadline.
- **Stopped**: `Serve` returned `http.ErrServerClosed`; the server listener is closed. Successful graceful shutdown does not imply hijacked connections were closed: `net/http.Server.Shutdown` does not own those connections.
- **Failed**: bind, serve, or shutdown failed; Windows returns a service-specific nonzero exit status for bind/serve and for a forced shutdown.

Invariants: a successful start owns one listener; Windows does not publish `Running` before binding; signal/service stop must stop accepts and wait for `Serve` to finish; a drain timeout closes active HTTP connections and remains an error; service stop must not restart its drain for repeated control requests.

### Transitions

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| Not listening | `net.Listen` succeeds | Listening | Start `Serve`; Windows publishes `Running`. |
| Not listening | bind fails | Failed | Windows returns service-specific code 1; Unix exits through `log.Fatal`. |
| Listening | unexpected `Serve` error | Failed | Windows returns service-specific code 1; Unix logs fatal error. |
| Listening | SIGINT/SIGTERM or Windows Stop/Shutdown | Stop pending | Stop accepts; call `Server.Shutdown` with the five-second deadline. |
| Stop pending | requests drain | Stopped | Wait for `Serve` to return `ErrServerClosed`, then return success. |
| Stop pending | deadline expires | Stopped / Failed | `shutdownServer` force-closes connections; preserve the deadline error; return failure. |
| Stop pending | more Windows control requests | Stop pending | Consume them while the same drain proceeds. |
| Stop pending | request channel closes | Stop pending | Disable that select case and continue waiting for drain completion. |

**Confirmed issue, P1 — stop before `Serve` takes listener ownership.** `Run` starts `Serve` in a goroutine and selects a signal; Windows also starts `Serve` in a goroutine. A stop can win that scheduling race. `Shutdown` marks the server closed but only closes tracked listeners. If `Serve` has not registered the listener yet, shutdown can finish while that listener is still open. When `Serve` runs, it returns `ErrServerClosed` and closes the listener. The old stop path did not wait for that to happen. `drainServer` now waits for `Serve` to observe shutdown, and `service.drain` keeps handling control requests while waiting. Regression coverage: `TestDrainServerWaitsForServeToObserveShutdown` gates `Serve` until shutdown reaches the join. The Windows tests exercise Stop before the accept loop and repeated Stop while an HTTP request drains, through the service handler rather than an installed service.

## 2. Response commitment, panic recovery, and hijack

Evidence: `httpserver/middleware.go` and `httpserver/httpserver_test.go`.

### States and invariants

- **Uncommitted**: no final header or body write; an ordinary panic can become HTTP 500.
- **Committed**: final status, body write, or supported flush started the HTTP response; a later panic must abort, not append a second response.
- **Hijacked**: the handler owns the connection, outside `net/http` server response and shutdown management. A panic after hijack must abort the handler and close the transferred connection.
- **Aborted**: `http.ErrAbortHandler` propagates without a second panic log.

Informational (non-101) headers do not commit the final response. Middleware writer wrappers retain supported flush/hijack capabilities and `ResponseController` can unwrap them.

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| Uncommitted | ordinary panic | Uncommitted → completed | Log panic and return 500. |
| Uncommitted | 1xx except 101 | Uncommitted | Record no final status; allow a later final status. |
| Uncommitted | final header, write, or supported flush | Committed | Record response state. |
| Uncommitted | successful hijack | Hijacked | Record transferred connection. |
| Committed | ordinary panic | Aborted | Log panic and re-panic `ErrAbortHandler`; never write a second response. |
| Hijacked | ordinary panic | Aborted | Log panic, close the hijacked connection, re-panic `ErrAbortHandler`. |
| Any | explicit `ErrAbortHandler` | Aborted | Re-panic without another panic log. |
| Any | unsupported flush | unchanged | Do not treat `ErrNotSupported` as commitment. |

**Confirmed issue, P1 — panic after hijack leaks a connection.** `net/http` explicitly excludes hijacked connections from `Server.Shutdown` and does not close one during ordinary response recovery. The middleware tracked only a boolean, so after a panic it could not close the connection it had transferred. It now records the successful hijack's `net.Conn`, unwraps response writers when finding optional `Hijacker` support, and closes the connection on panic. Regression coverage: `TestWithRequestLoggingAndRecoveryAbortsAndClosesHijackedConnection`; existing tests cover writer capabilities, flush, and response commitment.

## 3. Mounted routes and application URL construction

Evidence: `basepath/basepath.go` and `basepath/basepath_test.go`.

### States and invariants

- **Outside mount**: dispatch to optional fallback, otherwise 404.
- **Bare mount**: GET may dispatch to `bare`; otherwise redirect to the slash form.
- **Mounted path**: remove exactly the mount prefix, preserving the request's escaped segment spelling for the application.
- **Application target**: split path from query/fragment; canonicalize the path and prepend the normalized escaped base path; keep query and fragment out of path normalization.

Invariants: mount matching is literal, encoded slashes stay inside a path segment, the default bare redirect uses the escaped mount path, and browser-recognized path separators or dot segments cannot escape the canonical application target.

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| Outside mount | request matches literal `<mount>/...` | Mounted path | Strip mount and call app. |
| Outside mount | request matches bare mount and GET `bare` exists | Bare mount | Call `bare`. |
| Outside mount | request matches bare mount otherwise | Redirect | Redirect to escaped `<mount>/`, preserve raw query and method/body via temporary redirect. |
| Outside mount | no mount match, fallback exists | Outside mount | Call fallback. |
| Outside mount | no mount match, no fallback | Outside mount | ServeMux returns 404. |
| Any app target | path has URL-encoded dot segment | Application target | Decode only exact `.`/`..` segments before cleaning. A terminal encoded dot segment retains the implied directory slash. |
| Any app target | path contains backslash or control separator | Application target | Percent-encode the path character before cleaning; do not let browser path parsing reinterpret it. |
| Any app target | retry follows redirect | Mounted path | Same canonical route and query reach the app. |

**Previously fixed, regression retained — escaped bare-mount redirect.** For a mount such as `/a%2Fb`, Go ServeMux redirects from the escaped request path. Building a default redirect from the decoded path can route the retry to `/a/b/`, which is not the literal mount. The current redirect uses the canonical escaped mount. `TestMountDefaultRedirectPreservesEscapedPathAndPost` verifies the POST body, query, and final mounted request end to end.

**Confirmed issue, P1 — encoded dot segments can escape the app after redirect.** `Builder.URL` previously used `path.Clean` on an escaped target, leaving browser-recognized `%2e%2e` and mixed `.%2e` segments intact. A browser following the generated `/app/%2e%2e/admin` URL resolves it outside `/app`. It now canonicalizes those segments before joining the mount. Regression coverage: `TestBuilderURL` covers lowercase, uppercase, and mixed encoded dot segments. It verifies mount containment and preserves the slash implied by a terminal encoded dot at both the app root and a nested route.

## 4. Same-origin request admission

Evidence: `sameorigin/sameorigin.go`, `sameorigin/sameorigin_test.go`, and the protected POST route in `example/main.go`.

### States and invariants

- **Admitted**: exactly one valid `Origin` matches the request scheme, hostname, and effective port; or, only when Origin is absent, exactly one valid matching `Referer`.
- **Rejected**: missing/malformed/multiple source headers, wrong scheme/host/port, Origin with path/query/fragment/userinfo, or Referer with fragment.
- **Trusted-proxy scheme**: only the dedicated wrapper considers the first `X-Forwarded-Proto` value on non-TLS requests; actual TLS takes precedence.

Invariant: a malformed or ambiguous Origin never falls back to Referer; admission is decided from the current request only. Header names are case-insensitive, values are not trusted as an origin merely because their host matches.

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| Unchecked | one valid matching Origin | Admitted | Call protected handler. |
| Unchecked | invalid or duplicate Origin | Rejected | Return 403; do not fall back to Referer. |
| Unchecked | Origin absent; one valid matching Referer | Admitted | Call protected handler. |
| Unchecked | missing, invalid, or duplicate Referer | Rejected | Return 403. |
| Unchecked | trusted-proxy wrapper and non-TLS forwarded scheme is `http`/`https` | Unchecked | Compare using that scheme. |
| Unchecked | direct wrapper, invalid forwarded value, or actual TLS | Unchecked | Ignore forwarded scheme; use transport scheme. |

**Confirmed issue, P1 — ambiguous or non-origin Origin values can pass.** The previous check used `Header.Get`, which silently selected one value when a request supplied repeated Origin headers. It also compared host and scheme without rejecting path, query, fragment, or userinfo; for example, `http://example.test/other` could pass the host check. Origin is now required to be a single origin-form URL and duplicate Origin/Referer values are rejected. Regression coverage: `TestRequire` includes those reachable malformed and repeated-header cases.

## 5. Template load, cache, execution, and retry

Evidence: `render/render.go`, `render/render_test.go`, and the Go `html/template` contracts. Renderer cache keys are template names; the cache is shared across concurrent requests. Request-specific function maps use clones, not a mutable cached template.

### States and invariants

- **Absent**: no cache entry exists for a name.
- **Loading**: one entry performs parse for a name; concurrent requests share its result.
- **Ready**: a successfully parsed template is reused concurrently. RequestFuncs renders clone it before adding per-response functions.
- **Invalid**: parse or contextual-escape failure; it is not permanent cache state. A later request retries against the current filesystem.
- **Request failure**: data/function execution fails for this response; it does not evict a valid template unless the error is the template's contextual-escape `*template.Error`.

Invariants: one name has one in-flight parse; only successful templates remain cached; per-request functions do not leak across responses; output is buffered until template execution succeeds, so a template error can still return a clean 500.

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| Absent | first request | Loading | Atomically publish one lazy `sync.OnceValues` entry. |
| Loading | concurrent request | Loading / Ready | Join the same parse result. |
| Loading | parse succeeds | Ready | Cache and execute the template. |
| Loading | parse fails | Absent | Remove failed entry, return 500; next request retries. |
| Ready | ordinary request | Ready | Execute cached template into a per-response buffer. |
| Ready | RequestFuncs configured | Ready | Clone cached template; apply only this response's functions; execute clone. |
| Ready | template escaping fails | Absent | Remove unusable cached template; return 500; next request reparses. |
| Ready | request data/function execution error | Ready | Return 500 for this response; retain the valid template. |

**Confirmed issue, P2 — concurrent first use parses the same template multiple times.** Each first caller previously parsed independently and ignored `LoadOrStore`'s winner. `html/template` contextual escaping mutates the template, so parallel parses of the same name duplicate work and make escaping state harder to reason about. The cache now stores one per-name lazy load. Parse failures are removed rather than retained, so a later request can retry after the filesystem recovers. Regression coverage: `TestRenderConcurrentFirstUse` gates the first parse and counts page reads. `TestRenderRetriesParseFailure` and `TestRenderRetriesInvalidTemplateAfterCorrection` verify recovery from parse and contextual escaping failures.

## 6. Browser navigation highlighting

Evidence: the inline navigation script in `render/base.html`; it runs independently for each page load and does not persist state.

States: **No current link**, **Current link** (`aria-current="page"`), and **Ancestor link** (active CSS class without `aria-current`).

Invariant: compare only same-origin links. Compare path segments by byte, including bytes that are not valid UTF-8. An encoded slash stays within its segment. An ancestor matches only at a segment boundary; `data-exact="1"` disables ancestor matching.

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| No current link | same-origin link canonical path equals location path | Current link | Set `aria-current="page"`; add active class. |
| No current link | non-exact same-origin link is a segment-boundary ancestor | Ancestor link | Add active class only. |
| Any | cross-origin link | unchanged | Skip it. |
| Any | link is neither exact nor a segment-boundary ancestor | No current link | Leave inactive. |

**Confirmed issue, P2 — equivalent escaped paths can miss active navigation.** Raw `URL.pathname` strings can spell the same route differently. A UTF-8 decoder also rejects segments such as `%FFx`, which the router accepts as bytes; merely uppercasing escapes still leaves it unequal to `%ff%78`. Navigation now canonicalizes bytes without merging segments. Under the fixture's exact-hash CSP, Chromium checks exact and ancestor matches, and verifies that a literal slash or a different byte does not match.

## 7. PWA manifest and static asset response

Evidence: `pwa/pwa.go`, `render/render.go`, `render/static.go`, `pwa/pwa_test.go`, and `render/static_test.go`.

PWA states are **Disabled** when renderer config has no PWA, **Enabled** with a stable manifest built at renderer creation, and **Served** for GET/HEAD. Invariants: disabled metadata is omitted and its handler returns 404; enabled install URLs, scope, and ID use the normalized mount; HEAD returns the same metadata headers without a body. Static asset lookup checks app assets first, then embedded shared assets; non-NotExist errors stop lookup; no match is a 404. These handlers are request-local/stateless; there is no service worker, offline state, or write retry.

| Current | Event / guard | Next | Action / result |
|---|---|---|---|
| Disabled | manifest GET/HEAD | Disabled | Return 404. |
| Enabled | GET manifest | Served | Return JSON manifest and content type. |
| Enabled | HEAD manifest | Served | Return content type and no body. |
| Static lookup | app file exists | Served | Serve app file. |
| Static lookup | app file absent, shared file exists | Served | Serve embedded shared file. |
| Static lookup | non-NotExist open error | Failed response | Stop overlay lookup and let FileServer report the error. |
| Static lookup | both files absent | Not found | FileServer returns 404. |

## Issue priority and regression map

| Priority | Issue group | User-visible impact | Regression coverage |
|---|---|---|---|
| P1 | Shutdown lifecycle | Process/service can report stopped while its listener or Serve goroutine is still alive after a startup-stop race. | `httpserver.TestDrainServerWaitsForServeToObserveShutdown`; Windows `TestWindowsServiceStopsDuringStartup` and `TestWindowsServiceDrainsDespiteRepeatedStop`. |
| P1 | Hijack recovery | A panicking upgraded handler can leave a transferred connection open and outside server shutdown management. | `httpserver.TestWithRequestLoggingAndRecoveryAbortsAndClosesHijackedConnection`. |
| P1 | Same-origin admission | Malformed/ambiguous headers can pass a state-changing route's origin check. | `sameorigin.TestRequire`. |
| P1 | Mounted URL navigation | Following a URL with encoded dot segments can escape the app mount; escaped bare-mount retry remains covered. | `basepath.TestBuilderURL`; `basepath.TestMountDefaultRedirectPreservesEscapedPathAndPost`. |
| P2 | Template cache and retry | Parallel first requests can duplicate parsing; an unusable escaped template can poison future retries. | `render.TestRenderConcurrentFirstUse`, `TestRenderRetriesParseFailure`, `TestRenderRetriesInvalidTemplateAfterCorrection`. |
| P2 | Browser navigation | Equivalent escaped route spellings can leave the correct nav link inactive. | `testdata/browser/check.mjs` checks equivalent ASCII and non-UTF-8 paths, exact and ancestor matches, and distinct bytes and segment boundaries. |
