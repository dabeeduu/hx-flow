package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/dabeeduu/hx-flow/internal/analyzer/golang"
	"github.com/dabeeduu/hx-flow/internal/cache"
	"github.com/dabeeduu/hx-flow/internal/flow"
	"github.com/dabeeduu/hx-flow/internal/session"
	"github.com/dabeeduu/hx-flow/internal/tui"
)

type options struct {
	printOnly   bool
	warm        bool
	chooserFile string
}

func main() {
	var opts options
	flag.BoolVar(&opts.printOnly, "print", false, "print calls as text (always analyzes live, no cache)")
	flag.BoolVar(&opts.warm, "warm", false, "refresh the cache for the module containing the argument path, then exit")
	flag.StringVar(&opts.chooserFile, "chooser-file", "", "write the chosen file:line here instead of launching hx (for Helix keybindings)")
	arg := parseArgs()
	if err := run(arg, opts); err != nil {
		reportError(err, opts.chooserFile != "")
		os.Exit(1)
	}
}

// parseArgs accepts flags before or after the positional argument.
func parseArgs() string {
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: hx-flow [-print|-warm] [-chooser-file path] path/to/file.go:line")
		os.Exit(2)
	}
	arg := flag.Arg(0)
	if err := flag.CommandLine.Parse(flag.Args()[1:]); err != nil {
		os.Exit(2)
	}
	return arg
}

// Inside Helix's :insert-output anything on stdout/stderr lands in the buffer, so show errors on the terminal.
func reportError(err error, insideEditor bool) {
	tty := openTTY()
	if !insideEditor || tty == nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return
	}
	defer tty.Close()
	fmt.Fprintf(tty, "\x1b[2J\x1b[Hhx-flow error: %v\r\n\r\n[press enter]", err)
	bufio.NewReader(tty).ReadString('\n')
}

func run(arg string, opts options) error {
	if opts.warm {
		return warmCache(moduleRoot(arg))
	}
	file, line, err := parseLocation(arg)
	if err != nil {
		return err
	}
	if opts.printOnly {
		return printCalls(file, line)
	}
	return runTUI(file, line, opts.chooserFile)
}

func loadAnalysis(root string) (session.Analysis, error) {
	return golang.Load(root)
}

func openSession(root string) (session.Session, error) {
	store, err := cache.DefaultStore()
	if err != nil {
		return session.Session{}, err
	}
	return session.Open(store, root, loadAnalysis)
}

func warmCache(root string) error {
	sess, err := openSession(root)
	if err != nil {
		return err
	}
	if sess.Refresh == nil {
		return nil
	}
	_, err = sess.Refresh()
	return err
}

func runTUI(file string, line int, chooserFile string) error {
	root := moduleRoot(file)
	tty := openTTY()
	if tty != nil {
		defer tty.Close()
		fmt.Fprintf(tty, "\x1b[2J\x1b[Hhx-flow: opening %s ...", root)
	}
	sess, err := openSession(root)
	if err != nil {
		return err
	}
	sym, err := sess.Source.EnclosingFunc(file, line)
	if err != nil {
		return err
	}
	explorer, err := flow.NewExplorer(sess.Source, sym)
	if err != nil {
		return err
	}

	model := tui.New(explorer, root, tui.WithOrigin(string(sess.Origin), sess.Refresh != nil))
	program := tea.NewProgram(model, programOptions(tty)...)
	refreshed := startRefresh(program, sess)

	final, err := program.Run()
	if err != nil {
		return err
	}
	if !refreshed() {
		spawnDetachedWarm(root)
	}
	chosen, ok := final.(tui.Model).Chosen()
	if !ok {
		return nil
	}
	return openChosen(chosen, chooserFile)
}

func programOptions(tty *os.File) []tea.ProgramOption {
	options := []tea.ProgramOption{tea.WithAltScreen()}
	if tty != nil {
		// Inside Helix's :insert-output stdout is a pipe, so draw on the terminal directly.
		lipgloss.DefaultRenderer().SetOutput(termenv.NewOutput(tty))
		options = append(options, tea.WithInput(tty), tea.WithOutput(tty))
	}
	return options
}

// startRefresh runs the cache refresh in the background and reports whether it has finished.
func startRefresh(program *tea.Program, sess session.Session) (finished func() bool) {
	if sess.Refresh == nil {
		return func() bool { return true }
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		msg := tui.IndexReadyMsg{}
		ix, err := sess.Refresh()
		msg.Err = err
		if ix != nil {
			msg.Source = ix
		}
		program.Send(msg)
	}()
	return func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}

// When the user leaves before the refresh finished, let a detached process complete it for next time.
func spawnDetachedWarm(root string) {
	self, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(self, "-warm", root)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() == nil {
		cmd.Process.Release()
	}
}

func openChosen(loc flow.Location, chooserFile string) error {
	target := fmt.Sprintf("%s:%d", loc.File, loc.Line)
	if chooserFile != "" {
		return os.WriteFile(chooserFile, []byte(target), 0o600)
	}
	cmd := exec.Command("hx", target)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func openTTY() *os.File {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	return tty
}

func printCalls(file string, line int) error {
	started := time.Now()
	a, err := golang.Load(moduleRoot(file))
	if err != nil {
		return err
	}
	fmt.Printf("loaded in %s (%d package warnings)\n\n", time.Since(started).Round(time.Millisecond), len(a.Warnings()))

	sym, err := a.EnclosingFunc(file, line)
	if err != nil {
		return err
	}
	fmt.Printf("%s  %s:%d-%d\n", sym.Name, sym.File, sym.StartLine, sym.EndLine)

	calls, err := a.Calls(sym)
	if err != nil {
		return err
	}
	for _, c := range calls {
		fmt.Printf("  L%-4d %-10s %-10s %s\n", c.Line, c.DispatchKind, c.ResolutionStatus, c.Expr)
		for _, t := range c.Targets {
			fmt.Printf("          -> %s  %s:%d\n", t.Name, t.File, t.StartLine)
		}
	}
	return nil
}

func parseLocation(location string) (string, int, error) {
	i := strings.LastIndex(location, ":")
	if i < 0 {
		return "", 0, fmt.Errorf("expected file:line, got %q", location)
	}
	line, err := strconv.Atoi(location[i+1:])
	if err != nil {
		return "", 0, fmt.Errorf("invalid line in %q: %w", location, err)
	}
	abs, err := filepath.Abs(location[:i])
	return abs, line, err
}

// moduleRoot accepts a file or a directory (with an optional :line suffix) and returns the enclosing module directory.
func moduleRoot(path string) string {
	if i := strings.LastIndex(path, ":"); i > 0 {
		if _, err := strconv.Atoi(path[i+1:]); err == nil {
			path = path[:i]
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	dir := abs
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		dir = filepath.Dir(abs)
	}
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
	}
	return dir
}
