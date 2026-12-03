package discord

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type sendEditorSnapshot struct {
	Path       string `json:"path"`
	Text       string `json:"text"`
	Focused    bool   `json:"focused"`
	HasFocus   bool   `json:"has_focus"`
	Visibility string `json:"visibility"`
}

const jsSendEditorSnapshot = `(() => {
	const editor = document.querySelector('div[role="textbox"][data-slate-editor="true"]');
	const read = node => {
		if (node.nodeType !== Node.ELEMENT_NODE) return '';
		if (node.hasAttribute('data-slate-zero-width') || node.hasAttribute('data-slate-spacer')) return '';
		if (node.hasAttribute('data-slate-string')) return node.textContent;
		if (node.hasAttribute('data-slate-void')) {
			const key = Object.getOwnPropertyNames(node).find(key => key.startsWith('__reactFiber$'));
			let fiber = key && node[key];
			for (let depth = 0; fiber && depth < 6; depth++, fiber = fiber.return) {
				const element = fiber.memoizedProps?.element;
				if (!element) continue;
				if (element.type === 'emoji' && typeof element.emoji?.surrogate === 'string' && element.emoji.surrogate) {
					return element.emoji.surrogate;
				}
				break;
			}
			throw new Error('Unsupported composer inline element; leaving draft unchanged');
		}
		return Array.from(node.children, read).join('');
	};
	const text = editor ? Array.from(editor.children, read).join('\n').trim() : '';
	return {path: location.pathname, text,
		focused: !!editor && (document.activeElement === editor || editor.contains(document.activeElement)),
		has_focus: document.hasFocus(), visibility: document.visibilityState};
})()`

type sendRequest struct {
	RequestID string `json:"request_id"`
	Matches   bool   `json:"matches"`
	Nonce     string `json:"nonce,omitempty"`
	Status    int    `json:"http_status,omitempty"`
	Finished  bool   `json:"finished"`
	Failed    bool   `json:"failed"`
	MessageID string `json:"message_id,omitempty"`
}

type sendTrace struct {
	channelID string
	text      string
	replyTo   string
	requests  map[string]*sendRequest
}

func (trace *sendTrace) event(method string, raw json.RawMessage) {
	var event struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL      string `json:"url"`
			Method   string `json:"method"`
			PostData string `json:"postData"`
		} `json:"request"`
		Response struct {
			Status int `json:"status"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return
	}
	if method == "Network.requestWillBeSent" {
		endpoint, err := url.Parse(event.Request.URL)
		if err != nil || endpoint.Hostname() != "discord.com" || event.Request.Method != "POST" || !strings.HasPrefix(endpoint.Path, "/api/") || !strings.HasSuffix(endpoint.Path, "/channels/"+trace.channelID+"/messages") {
			return
		}
		var body struct {
			Content string          `json:"content"`
			Nonce   json.RawMessage `json:"nonce"`
			Reply   struct {
				MessageID string `json:"message_id"`
			} `json:"message_reference"`
		}
		matches := json.Unmarshal([]byte(event.Request.PostData), &body) == nil && body.Content == trace.text && body.Reply.MessageID == trace.replyTo
		if trace.requests == nil {
			trace.requests = make(map[string]*sendRequest)
		}
		trace.requests[event.RequestID] = &sendRequest{RequestID: event.RequestID, Matches: matches, Nonce: strings.Trim(string(body.Nonce), `"`)}
		return
	}
	request := trace.requests[event.RequestID]
	if request == nil {
		return
	}
	switch method {
	case "Network.responseReceived":
		request.Status = event.Response.Status
	case "Network.loadingFinished":
		request.Finished = true
	case "Network.loadingFailed":
		request.Failed = true
	}
}

func (trace *sendTrace) confirm(ctx context.Context, session *cdpSession) string {
	for _, request := range trace.requests {
		if request.MessageID != "" {
			return request.MessageID
		}
		if !request.Matches || !request.Finished || request.Status < 200 || request.Status >= 300 {
			continue
		}
		raw, err := session.call(ctx, "Network.getResponseBody", map[string]any{"requestId": request.RequestID})
		if err != nil {
			continue
		}
		request.MessageID = trace.messageID(raw, request.Nonce)
		if request.MessageID != "" {
			return request.MessageID
		}
	}
	return ""
}

func (trace *sendTrace) messageID(raw json.RawMessage, nonce string) string {
	var envelope struct {
		Body          string `json:"body"`
		Base64Encoded bool   `json:"base64Encoded"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return ""
	}
	body := []byte(envelope.Body)
	if envelope.Base64Encoded {
		var err error
		body, err = base64.StdEncoding.DecodeString(envelope.Body)
		if err != nil {
			return ""
		}
	}
	var message struct {
		ID        string          `json:"id"`
		ChannelID string          `json:"channel_id"`
		Content   string          `json:"content"`
		Nonce     json.RawMessage `json:"nonce"`
		Reply     struct {
			MessageID string `json:"message_id"`
		} `json:"message_reference"`
	}
	if json.Unmarshal(body, &message) != nil || !isSnowflake(message.ID) || message.ChannelID != trace.channelID || message.Content != trace.text || message.Reply.MessageID != trace.replyTo {
		return ""
	}
	if nonce != "" && strings.Trim(string(message.Nonce), `"`) != nonce {
		return ""
	}
	return message.ID
}

func (trace *sendTrace) rejected() bool {
	if len(trace.requests) == 0 {
		return false
	}
	for _, request := range trace.requests {
		if !request.Finished || request.Status < 400 || request.Status >= 500 || request.Status == 408 {
			return false
		}
	}
	return true
}

type webSendReceipt struct {
	CreatedAt time.Time          `json:"created_at"`
	UpdatedAt time.Time          `json:"updated_at"`
	Digest    string             `json:"digest"`
	Result    WebSendResult      `json:"result"`
	Before    sendEditorSnapshot `json:"before"`
	After     sendEditorSnapshot `json:"after"`
	Requests  []*sendRequest     `json:"requests,omitempty"`
}

func sendReceiptPath(opts WebSendOptions) (string, string) {
	payload, _ := json.Marshal([]string{opts.GuildID, opts.ChannelID, opts.ReplyTo, opts.Text})
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	key := digest
	if opts.RequestID != "" {
		key = fmt.Sprintf("%x", sha256.Sum256([]byte("request:"+opts.RequestID)))
	}
	return filepath.Join(opts.Home, ".fen", "discord", "web-send-receipts", key+".json"), digest
}

func readSendReceipt(path, digest string, explicitID bool) (*webSendReceipt, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var receipt webSendReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return nil, err
	}
	if receipt.Digest != digest {
		return nil, errors.New("discord web-send: request ID already used for different content or conversation")
	}
	if receipt.Result.Status == "sent" && !explicitID && time.Since(receipt.UpdatedAt) > 10*time.Minute {
		return nil, nil
	}
	if receipt.Result.Status == "not_sent" {
		return nil, nil
	}
	return &receipt, nil
}

func writeSendReceipt(path string, receipt *webSendReceipt) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".receipt-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(raw); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
