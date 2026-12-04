package computer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func Command(ctx context.Context, home string, args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: computer start|status|done|cdp|tabs|open|nav|wait|snapshot|click|fill|select|press|eval|screenshot|upload|download|close-tab|desktop ...")
	}
	if len(args) == 1 && args[0] == "serve" {
		return Serve(ctx, home)
	}
	switch args[0] {
	case "tabs", "open", "nav", "wait", "snapshot", "click", "fill", "select", "press", "eval", "screenshot", "upload", "download", "close-tab", "desktop":
		return runAgentCommand(ctx, home, args[0], args[1:], output)
	}
	method, path := "GET", ""
	var body []byte
	switch {
	case len(args) == 4 && args[0] == "start":
		method, path = "POST", "/sessions"
		payload := map[string]any{"project": args[1], "url": args[2], "title": args[3]}
		if handle, ok, _ := board.EnvRunHandle(); ok && handle.Project == args[1] && handle.Number > 0 {
			payload["number"] = handle.Number
		}
		body, _ = json.Marshal(payload)
	case len(args) == 2 && args[0] == "status":
		path = "/status?id=" + url.QueryEscape(args[1])
	case len(args) == 2 && args[0] == "done":
		method, path = "POST", "/done?id="+url.QueryEscape(args[1])
	case len(args) == 1 && args[0] == "cdp":
		path = "/cdp"
	default:
		return errors.New("usage: computer start PROJECT URL MESSAGE | status ID | done ID | cdp | tabs | open | nav | wait | snapshot | click | fill | select | press | eval | screenshot | upload | download | close-tab | desktop")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return DialService(ctx, home) }}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	request, err := http.NewRequestWithContext(ctx, method, "http://computer.fennec"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("computer request failed (%d): %s", response.StatusCode, message)
	}
	_, err = io.Copy(output, io.LimitReader(response.Body, 1<<20))
	return err
}

func runAgentCommand(ctx context.Context, home, sub string, args []string, output io.Writer) error {
	ep, err := QueryCDP(ctx, home)
	if err != nil {
		return err
	}
	writeJSON := func(v any) error {
		enc := json.NewEncoder(output)
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}

	switch sub {
	case "tabs":
		tabs, err := ListTabs(ctx, ep)
		if err != nil {
			return err
		}
		return writeJSON(map[string]any{"tabs": tabs})

	case "open":
		fs := flag.NewFlagSet("open", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		bg := fs.Bool("background", true, "open tab in background without stealing human focus")
		fg := fs.Bool("foreground", false, "activate tab in foreground")
		waitIdle := fs.Int("idle-ms", 150, "wait for network idle ms (0 to skip)")
		timeoutMs := fs.Int("timeout", 15000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: computer open [--background|--foreground] [--idle-ms N] URL")
		}
		background := *bg && !*fg
		targetID, err := OpenTabCDP(ctx, ep, fs.Arg(0), background)
		if err != nil {
			return err
		}
		if *waitIdle > 0 {
			if page, perr := AttachPage(ctx, ep, targetID); perr == nil {
				_ = page.WaitReady(ctx, WaitOptions{
					Timeout: time.Duration(*timeoutMs) * time.Millisecond,
					IdleMs:  *waitIdle,
				})
				page.Close()
			}
		}
		return writeJSON(map[string]any{"target_id": targetID, "url": fs.Arg(0), "background": background})

	case "close-tab":
		if len(args) != 1 {
			return errors.New("usage: computer close-tab TARGET_ID")
		}
		if err := CloseTabCDP(ctx, ep, args[0]); err != nil {
			return err
		}
		return writeJSON(map[string]any{"closed": args[0]})

	case "nav":
		fs := flag.NewFlagSet("nav", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		idleMs := fs.Int("idle-ms", 150, "network idle window ms")
		selector := fs.String("selector", "", "optional CSS/@ref selector to wait for")
		timeoutMs := fs.Int("timeout", 15000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: computer nav [--tab ID] [--idle-ms N] [--selector SEL] URL")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		err = page.Navigate(ctx, fs.Arg(0), WaitOptions{
			Timeout:  time.Duration(*timeoutMs) * time.Millisecond,
			IdleMs:   *idleMs,
			Selector: *selector,
		})
		if err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "url": fs.Arg(0), "ready": true})

	case "wait":
		fs := flag.NewFlagSet("wait", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		idleMs := fs.Int("idle-ms", 150, "network idle window ms")
		selector := fs.String("selector", "", "CSS or @ref selector")
		text := fs.String("text", "", "visible text substring")
		urlSub := fs.String("url", "", "URL substring")
		timeoutMs := fs.Int("timeout", 10000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		err = page.WaitReady(ctx, WaitOptions{
			Timeout:     time.Duration(*timeoutMs) * time.Millisecond,
			IdleMs:      *idleMs,
			Selector:    *selector,
			Text:        *text,
			URLContains: *urlSub,
		})
		if err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "ready": true})

	case "snapshot":
		fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		if err := fs.Parse(args); err != nil {
			return err
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		snap, err := page.Snapshot(ctx)
		if err != nil {
			return err
		}
		return writeJSON(snap)

	case "click":
		fs := flag.NewFlagSet("click", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		timeoutMs := fs.Int("timeout", 5000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: computer click [--tab ID] [--timeout MS] SELECTOR_OR_REF")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		if err := page.Click(ctx, fs.Arg(0), time.Duration(*timeoutMs)*time.Millisecond); err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "clicked": fs.Arg(0)})

	case "fill":
		fs := flag.NewFlagSet("fill", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		timeoutMs := fs.Int("timeout", 5000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: computer fill [--tab ID] [--timeout MS] SELECTOR_OR_REF VALUE")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		if err := page.Fill(ctx, fs.Arg(0), fs.Arg(1), time.Duration(*timeoutMs)*time.Millisecond); err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "filled": fs.Arg(0)})

	case "select":
		fs := flag.NewFlagSet("select", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		timeoutMs := fs.Int("timeout", 5000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: computer select [--tab ID] [--timeout MS] SELECTOR_OR_REF VALUE")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		if err := page.Select(ctx, fs.Arg(0), fs.Arg(1), time.Duration(*timeoutMs)*time.Millisecond); err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "selected": fs.Arg(1)})

	case "press":
		fs := flag.NewFlagSet("press", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: computer press [--tab ID] KEY")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		if err := page.Press(ctx, fs.Arg(0)); err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "pressed": fs.Arg(0)})

	case "eval":
		fs := flag.NewFlagSet("eval", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: computer eval [--tab ID] EXPRESSION")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		val, err := page.Eval(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "value": val})

	case "screenshot":
		fs := flag.NewFlagSet("screenshot", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		outPath := fs.String("out", "", "output file path")
		format := fs.String("format", "jpeg", "jpeg, webp, or png")
		quality := fs.Int("quality", 75, "compression quality (1-100)")
		full := fs.Bool("full", false, "capture full scrollable page")
		if err := fs.Parse(args); err != nil {
			return err
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		data, err := page.Screenshot(ctx, ScreenshotOptions{
			Format:   *format,
			Quality:  *quality,
			FullPage: *full,
		})
		if err != nil {
			return err
		}
		dst := *outPath
		if dst == "" {
			ext := *format
			if ext == "jpeg" {
				ext = "jpg"
			}
			dst = filepath.Join(os.TempDir(), fmt.Sprintf("fennec-shot-%s.%s", randomHex(6), ext))
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "path": dst, "bytes": len(data), "format": *format})

	case "upload":
		fs := flag.NewFlagSet("upload", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		timeoutMs := fs.Int("timeout", 5000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return errors.New("usage: computer upload [--tab ID] SELECTOR_OR_REF FILE...")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		if err := page.Upload(ctx, fs.Arg(0), fs.Args()[1:], time.Duration(*timeoutMs)*time.Millisecond); err != nil {
			return err
		}
		return writeJSON(map[string]any{"target_id": page.TargetID, "uploaded": fs.Args()[1:]})

	case "download":
		fs := flag.NewFlagSet("download", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		tab := fs.String("tab", "", "target tab ID")
		outPath := fs.String("out", "", "destination file or directory path")
		timeoutMs := fs.Int("timeout", 30000, "timeout in ms")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: computer download [--tab ID] [--out PATH] SELECTOR_OR_REF")
		}
		page, err := AttachPage(ctx, ep, *tab)
		if err != nil {
			return err
		}
		defer page.Close()
		res, err := page.Download(ctx, fs.Arg(0), *outPath, time.Duration(*timeoutMs)*time.Millisecond)
		if err != nil {
			return err
		}
		return writeJSON(res)

	case "desktop":
		return runDesktopCommand(ctx, ep, args, output)
	}
	return fmt.Errorf("unknown computer subcommand %q", sub)
}

func runDesktopCommand(ctx context.Context, ep CDPEndpoint, args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: computer desktop screenshot|click|type|key ...")
	}
	writeJSON := func(v any) error {
		enc := json.NewEncoder(output)
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}
	switch args[0] {
	case "screenshot":
		fs := flag.NewFlagSet("desktop screenshot", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		outPath := fs.String("out", "", "output file path")
		format := fs.String("format", "jpeg", "jpeg or png")
		quality := fs.Int("quality", 75, "JPEG quality (1-100)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, w, h, err := DesktopScreenshot(ctx, ep.VNCSock, *format, *quality)
		if err != nil {
			return err
		}
		dst := *outPath
		if dst == "" {
			ext := "jpg"
			if *format == "png" {
				ext = "png"
			}
			dst = filepath.Join(os.TempDir(), fmt.Sprintf("fennec-desktop-%s.%s", randomHex(6), ext))
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			return err
		}
		return writeJSON(map[string]any{"path": dst, "width": w, "height": h, "bytes": len(data), "format": *format})

	case "click":
		fs := flag.NewFlagSet("desktop click", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		button := fs.String("button", "left", "left, middle, or right")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: computer desktop click [--button left|middle|right] X Y")
		}
		x, err1 := strconv.Atoi(fs.Arg(0))
		y, err2 := strconv.Atoi(fs.Arg(1))
		if err1 != nil || err2 != nil {
			return errors.New("x and y must be integers")
		}
		if err := DesktopClick(ctx, ep.VNCSock, x, y, *button); err != nil {
			return err
		}
		return writeJSON(map[string]any{"clicked": []int{x, y}, "button": *button})

	case "key":
		if len(args) != 2 {
			return errors.New("usage: computer desktop key KEY_OR_COMBO")
		}
		if err := DesktopKey(ctx, ep.VNCSock, args[1]); err != nil {
			return err
		}
		return writeJSON(map[string]any{"key": args[1]})

	case "type":
		if len(args) != 2 {
			return errors.New("usage: computer desktop type TEXT")
		}
		if err := DesktopType(ctx, ep.VNCSock, args[1]); err != nil {
			return err
		}
		return writeJSON(map[string]any{"typed": len(args[1])})

	default:
		return fmt.Errorf("unknown desktop subcommand %q", args[0])
	}
}
