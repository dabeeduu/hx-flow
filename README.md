# hx-flow

Keyboard-first TUI for exploring Go call flow from a cursor position, built for [Helix](https://helix-editor.com).
Start at a function, step **down** into its callees or **up** to its callers (including
route registrations passed as function values), and jump back into Helix at the exact line.

Only statically grounded edges are shown. Interface calls list implementation candidates (`?`);
calls it cannot resolve are marked `!` instead of guessed.

## Install

```sh
go install github.com/dabeeduu/hx-flow/cmd/hx-flow@latest   # needs Go >= 1.20; binary lands in $(go env GOPATH)/bin
```

## Use

```sh
hx-flow path/to/file.go:LINE          # TUI
hx-flow -print path/to/file.go:LINE   # plain text, always analyzes live
hx-flow -warm path/to/module          # refresh the cache and exit
```

| Key | Action |
|---|---|
| `j` / `k` | select call |
| `enter` / `l` | go into the selected callee |
| `u` / `K` | go up to a caller (picker if several) |
| `tab` | next target when a call has several candidates |
| `b` / `h` / `esc` | back |
| `o` | open the highlighted line in Helix |
| `O` | open the selected target's definition in Helix |
| `q` | quit without opening |

## Helix keybinding

Same pattern as yazi's chooser file. Add to `[keys.normal]` in `config.toml`:

```toml
C-g = [
	':sh rm -f /tmp/hx-flow-target',
	':insert-output hx-flow "%{buffer_name}:%{cursor_line}" --chooser-file=/tmp/hx-flow-target',
	':sh printf "\x1b[?1049h\x1b[?2004h" > /dev/tty',
	':open %sh{cat /tmp/hx-flow-target}',
	':redraw',
]
```

Needs Helix >= 25.07 (`%sh{}` expansion). Save the buffer first: hx-flow reads files from disk.

## Cache

A snapshot of every function, its calls and the caller index is stored per module in the user cache dir
(`~/Library/Caches/hx-flow` on macOS, `~/.cache/hx-flow` on Linux), keyed by a content hash of all `.go`, `go.mod`,
`go.sum` and `go.work` files. A matching cache opens in well under a second; a stale one is shown immediately
while a fresh index is built in the background and swapped in. Delete the directory to reset.

## Limits

- Go only. No runtime tracing or reflection; DI containers and dynamic dispatch show up as candidates or unresolved.
- Any `.go` change invalidates the whole module's cache (background rebuild, can take ~10-20 s on a large service).
- Unix only (the detached cache refresh uses `setsid`).
