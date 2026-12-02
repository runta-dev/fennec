package computer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

func Command(ctx context.Context, home string, args []string, output io.Writer) error {
	if len(args) == 1 && args[0] == "serve" {
		return Serve(ctx, home)
	}
	method, path := "GET", ""
	var body []byte
	switch {
	case len(args) == 4 && args[0] == "start":
		method, path = "POST", "/sessions"
		body, _ = json.Marshal(map[string]string{"project": args[1], "url": args[2], "title": args[3]})
	case len(args) == 2 && args[0] == "status":
		path = "/status?id=" + url.QueryEscape(args[1])
	case len(args) == 2 && args[0] == "done":
		method, path = "POST", "/done?id="+url.QueryEscape(args[1])
	case len(args) == 1 && args[0] == "cdp":
		path = "/cdp"
	default:
		return errors.New("usage: computer start PROJECT URL MESSAGE | status ID | done ID | cdp")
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
