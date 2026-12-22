# The web debugger: the engine's side

The beedance debugger runs in a web page: the module built for the web
(`GOOS=js`, `wasm/cmd/beedance-wasm`) serves the same Debug Adapter
Protocol adapter as `beedance -dap`, one message at a time, so a page
debugs a program as VS Code does, with nothing installed. This page is
what the engine gives such a page; [Debugging](debugging.md) is the
protocol, [wasm](../wasm/README.md) the module.

ApiaryTech's browser IDE on it, with a canvas of field devices wired to a
virtual PLC, is **beespace**, a commercial product of its own. Any page
may use the engine as this page describes, under beedance's licences.

## The module in a page

```mermaid
flowchart LR
    subgraph page[Page]
      ui[editor, panels, canvas]
      dc[DAP client]
      ui --> dc
    end
    subgraph worker[Web Worker]
      subgraph mod[beedance.wasm, GOOS=js]
        h[beedance.handle<br/>check, test, transpile,<br/>exportXML, importXML]
        d[beedance.dap<br/>wasm.DAP] --> srv[dap.Server] --> vs[vmdebug.Session] --> vm[VM]
      end
    end
    dc <-->|postMessage| d
    ui <-->|postMessage| h
```

- `globalThis.beedance.dap(onMessage, {yield})` starts a session; `send`
  takes a request, `onMessage` gets each response and event, `close()`
  ends it and frees what it holds. Running the module in a Web Worker
  keeps the page smooth while the VM runs.
- `globalThis.beedance.handle(request)` answers the toolchain's requests:
  `check` (with an outline of the POUs and each PROGRAM's located
  variables, for an editor's search and a canvas's labels), `test`,
  `transpile`, `exportXML` and `importXML` (a project as PLCopen XML,
  with a host's own settings as additional data), and an editor's: `lint`
  (package analyzer), `hover`, `complete`, `definition`, `references`,
  `rename` (package ide) and `diagrams` (each LD, FBD and SFC body drawn
  as SVG, with the names its live view reads); and `image`, a PROGRAM as
  a program image for a controller (`harden.EncodeImage`, base64, with
  its size, checksum and SHA-256), what the page sends a controller with
  the rig protocol's update ops (`doc/hil.md`).
- **No files in a browser**: `launch` takes the program's text
  (`source`); `beedance/onlineChange` takes the new text.

## The yield

GOOS=js is single-threaded and Go does not preempt there: a program left
running as fast as it goes must give the event loop back between scans,
or no `pause`, write or timer gets in. `vmdebug.Options.YieldEvery` and
`Yield` do it every `wasm.DAPYield` (16 ms). Measured with Go 1.27.2 in
the Web Worker of a page (Playwright 1.64.1), a free-running program:

| Browser | Yield | Scans a second | A request answered after (median, worst) | Paused after |
|---|---|---|---|---|
| Chromium | sleep 1 ms | 304 000 | 18 ms, 86 ms | 158 ms |
| Chromium | MessageChannel | 321 000 | 18 ms, 20 ms | 19 ms |
| Firefox | sleep 1 ms | 278 000 | 1 ms, 52 ms | 1 ms |
| Firefox | MessageChannel | 320 000 | 18 ms, 19 ms | 18 ms |
| WebKit | sleep 1 ms | 309 000 | 18 ms, 71 ms | 3 ms |
| WebKit | MessageChannel | 366 000 | 18 ms, 19 ms | 19 ms |

In a browser, yield by MessageChannel (`{yield: "message"}`): a request
waits at most about one `DAPYield`. Under Node.js keep the default sleep:
Node drains a self-posted port before its timers (a 200 ms timer then
fires after 18 s). `wasm/node/dap.mjs` checks the module under Node.js.

## For a simulator

What a page with virtual field devices needs, in `dap` and `vmdebug`
(see [Debugging](debugging.md) for the messages):

- **The I/O image** (`beedance/io`) and **inputs a scan at a time**
  (`beedance/setInputs`: a press shorter than a scan is still seen; forces
  win over inputs).
- **Scan events** (`beedance/scan`, with `scanEvents` in `launch`): the
  watched values and the I/O image while the program runs, so a page does
  not poll.
- **Plant models**: `PROGRAM PLANT_...` in the source, run after each scan
  on the same clock and I/O image, carried by online change; their
  variables are a scope while stopped.
- **The speed** (`beedance/speed`): simulated time at a multiple of real
  time, or as fast as it goes, changeable while it runs.
- **A run of a known length** (`beedance/stepScan` with `count`,
  `vmdebug.Session.StepScans`): N scans in one request, stopped between
  them only by what stops a run, for a page that checks what a program
  does (inputs set, N scans run, outputs read).
- **The trace** (`beedance/trace`): signals recorded at the end of every
  scan, the last scans kept, for a logic analyzer's view.
- **The graphical bodies live** (`beedance/diagrams`): each LD, FBD and SFC
  body of the program debugged, with `ide`'s live view of it (the
  variables shown, each wire's value, an SFC's active steps), a function
  block's body seen through an instance of it. Stopped, as the values are;
  running, as the last scan left them (`vmdebug.Session.SetSampled`).
  The drawing's contract: `data-var` on a contact, coil, pin or step,
  `data-expr` on a wire, `data-vals` and `data-val-expr(s)` on a value's
  text, `data-at="row:col"` an element's place in the source.

## The engines

`launch` takes `engine`: `vm` (the default) or `eval`, the evaluator,
which runs in the module as it is; the `version` reply's `engines` lists
them. The evaluator's session is the package's, one at a time: while a
program is debugged on it, the `test` op refuses the evaluator engine
rather than wait (a single thread would wait for ever), and a second
launch on it fails. The `go` engine (the program transpiled and built
with the Go toolchain, see [Debugging](debugging.md#engines)) runs in a
page that gives `beedance.dap` a `goStart` function (`wasm.GoStart`, on
`vmdebug.GoBuild.Start`):

```js
goStart({source, program, allowInputWrites}, onLine) → Promise<{send(line), close()}>
```

The page has the program built for GOOS=js, the module
`vmdebug.GoProgramFiles` makes (beespace's build service does it), and
runs it in a Web Worker: under GOOS=js the program reads its requests
from `globalThis.beedanceRecv(line)` and posts each reply line with
`postMessage`. The worker loads the `wasm_exec.js` of the Go that built
the program. The module never makes those files itself, so the lite build
keeps the transpiler out. Without `goStart`, the go engine needs the Go
toolchain, which a browser has not got, and the launch fails saying so.

## A configuration

`launch` with `programName` naming a `CONFIGURATION` debugs its tasks on
the VM (see [Debugging](debugging.md#a-configuration)); the `check`
reply's `configurations` lists the ones a source declares, for a page's
program selector.

## A smaller module

A page that never runs the tests or the transpiler builds the module with
`-tags lite` (see [wasm](../wasm/README.md#build)): about a quarter
smaller, and `version` says which ops it has. The debugger, the analyzer,
package ide and PLCopen are all in it. `-tags nodebug` leaves the
debugger out (no `dap`, no `vmdebug`, no `beedance.dap`), for a page
that runs programs with the `load` and `scan` ops and does not debug
them; `version` says `"debugger": false`.

## Editing a diagram

The `apply` op turns a gesture on a diagram (package ide's `Gesture`, the
ops beehive's diagram editor sends: `ld.contact`, `ld.coil`, `fbd.input`,
`sfc.step`, ...) into text edits and the source they make, refused when
the result reads worse than the source did. The page applies the edits
to its editor, so undo sees an ordinary edit; the text stays the truth.
