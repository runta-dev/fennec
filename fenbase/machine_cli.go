package fenbase

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// MachineCLIMain runs `fenbase machine ...` inside a session's sandbox
// (FEN-1235). It talks to the Fenbase server with the session's own
// capability (FENBASE_URL, FENBASE_SESSION_TOKEN):
//
//	fenbase machine ls                      machines this session can use
//	fenbase machine new <name> [minutes]    create a Runta cloud computer
//	fenbase machine renew <name> [minutes]  extend its lease
//	fenbase machine rm <name>               release (delete) it
//	fenbase machine connect <name>          ssh ProxyCommand (stdin/stdout)
func MachineCLIMain() bool {
	if len(os.Args) < 2 || os.Args[1] != "machine" || os.Getenv("FENBASE_SESSION_TOKEN") == "" {
		return false
	}
	if err := machineCLI(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "fenbase:", err)
		os.Exit(1)
	}
	os.Exit(0)
	return true
}

const machineUsage = `usage:
  fenbase machine ls                      list the machines you can ssh to
  fenbase machine new <name> [minutes]    create a Runta cloud computer (default lease 60 minutes)
  fenbase machine renew <name> [minutes]  extend its lease
  fenbase machine rm <name>               release it (the cloud computer is deleted)
then: ssh <name> '<command>'`

func machineClient() (*http.Client, string, error) {
	base, err := url.Parse(os.Getenv("FENBASE_URL"))
	if err != nil || base.Host == "" {
		return nil, "", errors.New("FENBASE_URL is not set; run this inside a Fenbase session")
	}
	// The sandbox reaches Fenbase directly; HTTP/1.1 so the connect stream
	// can be upgraded.
	transport := &http.Transport{Proxy: nil, ForceAttemptHTTP2: false, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	return &http.Client{Transport: transport}, base.Scheme + "://" + base.Host + "/mcp/machines", nil
}

func machineCLI(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(machineUsage)
		return nil
	}
	client, endpoint, err := machineClient()
	if err != nil {
		return err
	}
	token := os.Getenv("FENBASE_SESSION_TOKEN")
	if args[0] == "connect" {
		if len(args) != 2 {
			return errors.New("usage: fenbase machine connect <name>")
		}
		return machineConnect(client, endpoint+"/"+url.PathEscape(args[1])+"/connect", token)
	}
	call := func(action, name string, seconds int) (json.RawMessage, error) {
		body, _ := json.Marshal(map[string]any{"action": action, "machine": name, "seconds": seconds})
		request, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusOK {
			var failure struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(data, &failure) == nil && failure.Error != "" {
				return nil, errors.New(failure.Error)
			}
			return nil, errors.New(strings.TrimSpace(string(data)))
		}
		return data, nil
	}
	minutes := func() (int, error) {
		if len(args) < 3 {
			return 0, nil
		}
		value, err := strconv.Atoi(strings.TrimSuffix(args[2], "m"))
		if err != nil || value <= 0 {
			return 0, errors.New("minutes must be a positive number")
		}
		return value * 60, nil
	}
	type machine struct {
		Name    string    `json:"machine"`
		Kind    string    `json:"kind"`
		State   string    `json:"state"`
		Expires time.Time `json:"expires"`
		Error   string    `json:"error"`
	}
	switch args[0] {
	case "ls", "list":
		data, err := call("ls", "", 0)
		if err != nil {
			return err
		}
		var machines []machine
		json.Unmarshal(data, &machines)
		if len(machines) == 0 {
			fmt.Println("No machines yet. Create a Runta cloud computer with: fenbase machine new <name>")
			return nil
		}
		table := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(table, "NAME\tKIND\tSTATE\tLEASE UNTIL")
		for _, item := range machines {
			until := "-"
			if !item.Expires.IsZero() {
				until = item.Expires.UTC().Format("15:04 UTC")
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", item.Name, item.Kind, item.State, until)
		}
		table.Flush()
		fmt.Println("Run commands with: ssh <name> '<command>'")
		return nil
	case "new", "renew":
		if len(args) < 2 {
			return errors.New(machineUsage)
		}
		seconds, err := minutes()
		if err != nil {
			return err
		}
		started := time.Now()
		for {
			data, err := call(args[0], args[1], seconds)
			if err != nil {
				return err
			}
			var item machine
			json.Unmarshal(data, &item)
			if item.State == "ready" {
				if args[0] == "new" {
					fmt.Printf("%s is ready (%.0fs). Run commands with: ssh %s '<command>'\nLease until %s; extend with fenbase machine renew %s, release with fenbase machine rm %s.\n", item.Name, time.Since(started).Seconds(), item.Name, item.Expires.UTC().Format("15:04 UTC"), item.Name, item.Name)
				} else {
					fmt.Printf("%s lease extended until %s.\n", item.Name, item.Expires.UTC().Format("15:04 UTC"))
				}
				return nil
			}
			if args[0] == "renew" {
				fmt.Printf("%s is %s; lease until %s.\n", item.Name, item.State, item.Expires.UTC().Format("15:04 UTC"))
				return nil
			}
			if time.Since(started) > 10*time.Minute {
				return fmt.Errorf("%s is still %s after 10 minutes; run fenbase machine new %s again to keep waiting", item.Name, item.State, item.Name)
			}
			fmt.Fprintf(os.Stderr, "%s is %s...\n", item.Name, item.State)
		}
	case "rm", "release":
		if len(args) < 2 {
			return errors.New(machineUsage)
		}
		if _, err := call("rm", args[1], 0); err != nil {
			return err
		}
		fmt.Printf("%s released.\n", args[1])
		return nil
	}
	return errors.New(machineUsage)
}

// machineConnect is the ssh ProxyCommand: it asks Fenbase to open the
// machine's SSH stream and relays it over stdin and stdout.
func machineConnect(client *http.Client, endpoint, token string) error {
	request, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "fenbase-ssh")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		response.Body.Close()
		return errors.New(strings.TrimSpace(string(data)))
	}
	stream, ok := response.Body.(io.ReadWriteCloser)
	if !ok {
		return errors.New("connection could not be upgraded")
	}
	defer stream.Close()
	go func() {
		io.Copy(stream, os.Stdin)
		if closer, ok := stream.(interface{ CloseWrite() error }); ok {
			closer.CloseWrite()
		}
	}()
	_, err = io.Copy(os.Stdout, stream)
	return err
}
