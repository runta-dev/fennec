package discord

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSendResponseRequiresExactReceipt(t *testing.T) {
	trace := &sendTrace{channelID: "1576185850260226080", text: "same prefix but complete message", replyTo: "1577920581263953971"}
	message := map[string]any{"id": "1577953316384669749", "channel_id": trace.channelID, "content": trace.text, "nonce": "123", "message_reference": map[string]string{"message_id": trace.replyTo}}
	for _, variant := range []string{"valid", "base64", "prefix", "channel", "nonce", "reply", "invalid-id"} {
		t.Run(variant, func(t *testing.T) {
			copyMessage := make(map[string]any)
			for key, value := range message {
				copyMessage[key] = value
			}
			switch variant {
			case "prefix":
				copyMessage["content"] = trace.text + " from someone else"
			case "channel":
				copyMessage["channel_id"] = "111111111111111111"
			case "nonce":
				copyMessage["nonce"] = "456"
			case "reply":
				delete(copyMessage, "message_reference")
			case "invalid-id":
				copyMessage["id"] = "pending"
			}
			body, _ := json.Marshal(copyMessage)
			encoded := variant == "base64"
			if encoded {
				body = []byte(base64.StdEncoding.EncodeToString(body))
			}
			raw, _ := json.Marshal(map[string]any{"body": string(body), "base64Encoded": encoded})
			got := trace.messageID(raw, "123")
			want := ""
			if variant == "valid" || encoded {
				want = "1577953316384669749"
			}
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}

func TestSendEditorSerialization(t *testing.T) {
	if _, err := findChrome(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := launchChrome(ctx, t.TempDir(), "about:blank")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, text := range []string{"plain text", "line one\n\nline three", "Unicode 🙂 👍🏽 👩‍💻 🇸🇬 ❤️", "literal :slight_smile: and 🙂\nsecond line"} {
		t.Run(text, func(t *testing.T) {
			encoded, _ := json.Marshal(text)
			setup := `(() => {
				const text = ` + string(encoded) + `;
				document.body.innerHTML = '<div role="textbox" contenteditable="true" data-slate-editor="true"></div>';
				const editor = document.querySelector('[role="textbox"]');
				for (const line of text.split('\n')) {
					const block = editor.appendChild(document.createElement('div'));
					for (const {segment} of new Intl.Segmenter('en', {granularity:'grapheme'}).segment(line)) {
						const leaf = block.appendChild(document.createElement('span'));
						if (/\p{Extended_Pictographic}|\p{Regional_Indicator}/u.test(segment)) {
							leaf.setAttribute('data-slate-void', 'true');
							leaf.innerHTML = '<img alt=":emoji:"><span>:emoji:</span><span data-slate-spacer="true">\uFEFF</span>';
							leaf.__reactFiber$fixture = {return:{memoizedProps:{element:{type:'emoji',emoji:{surrogate:segment},children:[{text:''}]}}}};
						} else {
							leaf.setAttribute('data-slate-string', 'true');
							leaf.textContent = segment;
						}
					}
					if (!line) block.innerHTML = '<span data-slate-zero-width="n">\uFEFF<br></span>';
				}
				editor.focus();
			})()`
			if err := session.evalJSON(ctx, setup, nil); err != nil {
				t.Fatal(err)
			}
			var snapshot sendEditorSnapshot
			if err := session.evalJSON(ctx, jsSendEditorSnapshot, &snapshot); err != nil || snapshot.Text != text || !snapshot.Focused {
				t.Fatalf("snapshot=%+v want=%q err=%v", snapshot, text, err)
			}
		})
	}
	if err := session.evalJSON(ctx, `delete document.querySelector('[data-slate-void]').__reactFiber$fixture`, nil); err != nil {
		t.Fatal(err)
	}
	if err := session.evalJSON(ctx, jsSendEditorSnapshot, nil); err == nil {
		t.Fatal("unknown inline elements must prevent sending")
	}
}

func TestSendReceiptRetentionAndPermissions(t *testing.T) {
	opts := WebSendOptions{Home: t.TempDir(), ChannelID: "1576185850260226080", Text: "test"}
	path, digest := sendReceiptPath(opts)
	receipt := &webSendReceipt{Digest: digest, UpdatedAt: time.Now().Add(-24 * time.Hour), Result: WebSendResult{Status: "delivery_unknown"}}
	if err := writeSendReceipt(path, receipt); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("receipt permissions: %v %v", info, err)
	}
	if previous, err := readSendReceipt(path, digest, false); err != nil || previous == nil {
		t.Fatalf("uncertain deliveries must never expire: %v %v", previous, err)
	}
	if _, err := readSendReceipt(path, "different-content", true); err == nil {
		t.Fatal("request ID reuse with changed content must fail")
	}
	receipt.Result.Status = "sent"
	if err := writeSendReceipt(path, receipt); err != nil {
		t.Fatal(err)
	}
	if previous, err := readSendReceipt(path, digest, false); err != nil || previous != nil {
		t.Fatalf("automatic successful receipt should expire: %v %v", previous, err)
	}
	if previous, err := readSendReceipt(path, digest, true); err != nil || previous == nil {
		t.Fatalf("explicit request ID should not expire: %v %v", previous, err)
	}
}

func TestWebSendDeliveryAndRetry(t *testing.T) {
	for _, scenario := range []string{"accepted-without-dom", "multiline", "existing-draft", "reply-menu", "response-lost", "rejected", "no-key-delivery", "wrong-channel", "unrelated-draft"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			channelID := "1576185850260226080"
			messageID := "1577953316384669749"
			replyTo := ""
			if scenario == "reply-menu" {
				replyTo = "1577920581263953971"
			}
			text := "regression message"
			if scenario == "multiline" {
				text += "\nsecond line"
			}
			var submissions atomic.Int32
			var focusEnabled bool
			var selected bool
			menuPolls := 0
			editorText := ""
			if scenario == "existing-draft" {
				editorText = text
			}
			if scenario == "unrelated-draft" {
				editorText = "keep this draft"
			}
			upgrader := websocket.Upgrader{}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/devtools/", func(writer http.ResponseWriter, request *http.Request) {
				connection, err := upgrader.Upgrade(writer, request, nil)
				if err != nil {
					return
				}
				defer connection.Close()
				for {
					var command struct {
						ID     int    `json:"id"`
						Method string `json:"method"`
						Params struct {
							Expression, Type, Key, Text string
							Enabled                     bool
							Modifiers                   int
						} `json:"params"`
					}
					if connection.ReadJSON(&command) != nil {
						return
					}
					result := map[string]any{}
					switch command.Method {
					case "Target.createTarget":
						result["targetId"] = "test"
					case "Emulation.setFocusEmulationEnabled":
						focusEnabled = command.Params.Enabled
					case "Input.insertText":
						if selected {
							editorText = ""
							selected = false
						}
						editorText += command.Params.Text
					case "Input.dispatchKeyEvent":
						if command.Params.Type == "keyDown" && command.Params.Key == "Enter" && focusEnabled && scenario != "no-key-delivery" {
							if command.Params.Modifiers == 8 {
								if command.Params.Text == "\r" {
									editorText += "\n"
								}
								break
							}
							submissions.Add(1)
							body, _ := json.Marshal(map[string]any{"content": editorText, "nonce": "123", "message_reference": map[string]string{"message_id": replyTo}})
							_ = connection.WriteJSON(map[string]any{"method": "Network.requestWillBeSent", "params": map[string]any{"requestId": "send", "request": map[string]any{"method": "POST", "url": "https://discord.com/api/v9/channels/" + channelID + "/messages", "postData": string(body), "headers": map[string]string{"Authorization": "must-not-be-recorded"}}}})
							editorText = ""
							if scenario != "response-lost" {
								status := 200
								if scenario == "rejected" {
									status = 429
								}
								_ = connection.WriteJSON(map[string]any{"method": "Network.responseReceived", "params": map[string]any{"requestId": "send", "response": map[string]any{"status": status}}})
								_ = connection.WriteJSON(map[string]any{"method": "Network.loadingFinished", "params": map[string]any{"requestId": "send"}})
							}
						}
					case "Runtime.evaluate":
						var value any = true
						if strings.Contains(command.Params.Expression, "range.selectNodeContents(el)") {
							selected = true
						}
						path := "/channels/@me/" + channelID
						if scenario == "wrong-channel" {
							path = "/channels/@me/111111111111111111"
						}
						if command.Params.Expression == jsSendEditorSnapshot {
							value = sendEditorSnapshot{Path: path, Text: editorText, Focused: true, HasFocus: focusEnabled, Visibility: "visible"}
						} else if strings.Contains(command.Params.Expression, "has_editor:") {
							value = map[string]any{"path": path, "has_editor": true, "has_messages": true}
						} else if command.Params.Expression == jsReadMessages {
							value = []webDOMMessage{}
						} else if strings.Contains(command.Params.Expression, "x: r.left") {
							value = map[string]any{"found": true, "x": 100, "y": 100}
						} else if strings.Contains(command.Params.Expression, `return "no_button"`) {
							value = "no_button"
						} else if strings.Contains(command.Params.Expression, "#message-reply") {
							menuPolls++
							value = menuPolls >= 3
						}
						result["result"] = map[string]any{"value": value}
					case "Network.getResponseBody":
						body, _ := json.Marshal(map[string]any{"id": messageID, "channel_id": channelID, "content": text, "nonce": "123", "message_reference": map[string]string{"message_id": replyTo}})
						result["body"] = string(body)
					}
					if connection.WriteJSON(map[string]any{"id": command.ID, "result": result}) != nil {
						return
					}
				}
			})
			mux.HandleFunc("/json/close/test", func(http.ResponseWriter, *http.Request) {})
			server := &http.Server{Handler: mux}
			go func() { _ = server.Serve(listener) }()
			defer server.Close()
			socket := filepath.Join(home, ".fen", "computer", "service.sock")
			if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
				t.Fatal(err)
			}
			unixListener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			cdpServer := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				_ = json.NewEncoder(writer).Encode(sharedCDPInfo{Port: listener.Addr().(*net.TCPAddr).Port, WSURL: "ws://" + listener.Addr().String() + "/devtools/browser/test"})
			})}
			go func() { _ = cdpServer.Serve(unixListener) }()
			defer cdpServer.Close()
			opts := WebSendOptions{Home: home, SharedBrowser: true, ChannelID: channelID, Text: text, ReplyTo: replyTo}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			result, err := WebSend(ctx, opts, nil)
			switch scenario {
			case "accepted-without-dom", "multiline", "existing-draft", "reply-menu":
				if err != nil || result.Status != "sent" || result.MessageID != messageID {
					t.Fatalf("result=%+v err=%v", result, err)
				}
				duplicate, err := WebSend(ctx, opts, nil)
				if err != nil || !duplicate.Deduplicated || duplicate.MessageID != messageID || submissions.Load() != 1 {
					t.Fatalf("duplicate=%+v sends=%d err=%v", duplicate, submissions.Load(), err)
				}
			case "response-lost":
				if err == nil || result.Status != "delivery_unknown" {
					t.Fatalf("result=%+v err=%v", result, err)
				}
				_, err = WebSend(ctx, opts, nil)
				if err == nil || !strings.Contains(err.Error(), "refusing to resend") || submissions.Load() != 1 {
					t.Fatalf("unsafe retry: sends=%d err=%v", submissions.Load(), err)
				}
			case "rejected", "no-key-delivery":
				if err == nil || result.Status != "not_sent" {
					t.Fatalf("result=%+v err=%v", result, err)
				}
			case "wrong-channel", "unrelated-draft":
				if err == nil || submissions.Load() != 0 || !strings.Contains(err.Error(), "not_sent") {
					t.Fatalf("result=%+v sends=%d err=%v", result, submissions.Load(), err)
				}
			}
			path, _ := sendReceiptPath(opts)
			if raw, err := os.ReadFile(path); err == nil && strings.Contains(string(raw), "must-not-be-recorded") {
				t.Fatal("authorization leaked into receipt")
			}
			if scenario == "no-key-delivery" && submissions.Load() != 0 {
				t.Fatal(fmt.Sprintf("unexpected requests: %d", submissions.Load()))
			}
		})
	}
}

func TestProfileLockWaitsAndCancels(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "shared-web-poll")
	unlock, err := lockProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	acquired := make(chan error, 1)
	go func() {
		release, err := lockProfileContext(ctx, profile)
		if err == nil {
			release()
		}
		acquired <- err
	}()
	select {
	case err := <-acquired:
		unlock()
		t.Fatalf("contender should wait: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	if err := <-acquired; err != nil {
		t.Fatalf("contender failed after release: %v", err)
	}
	unlock, err = lockProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	cancelled, stop := context.WithCancel(context.Background())
	go func() {
		release, err := lockProfileContext(cancelled, profile)
		if err == nil {
			release()
		}
		acquired <- err
	}()
	stop()
	if err := <-acquired; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
