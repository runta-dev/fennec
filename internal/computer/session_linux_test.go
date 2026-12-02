package computer

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestValidateURL(t *testing.T) {
	for _, address := range []string{"file:///etc/passwd", "javascript:alert(1)", "https://user:password@example.com", "--no-sandbox", "https://"} {
		if ValidateURL(address) == nil {
			t.Fatalf("accepted %q", address)
		}
	}
	for _, address := range []string{"https://example.com/login", "http://127.0.0.1:1234/login"} {
		if err := ValidateURL(address); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLivePrivateScreen(t *testing.T) {
	if os.Getenv("FENNEC_COMPUTER_LIVE") != "1" {
		t.Skip("requires installed cloud browser dependencies")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	website := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/done" {
			if request.FormValue("user") != "demo" || request.FormValue("password") != "test" {
				http.Error(writer, "invalid input", 400)
				return
			}
			io.WriteString(writer, "Signed in")
			return
		}
		writer.Header().Set("Content-Type", "text/html")
		io.WriteString(writer, `<form action="/done"><input name="user" autofocus><input name="password" type="password"><button>Sign in</button></form>`)
	}))
	defer website.Close()
	session, err := Start(ctx, website.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close(); os.RemoveAll(session.Root) })
	connection, err := session.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	connection.SetDeadline(time.Now().Add(10 * time.Second))
	read := func(size int) []byte {
		data := make([]byte, size)
		if _, err := io.ReadFull(connection, data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	write := func(data []byte) {
		if _, err := connection.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if string(read(12)) != "RFB 003.008\n" {
		t.Fatal("unexpected RFB version")
	}
	write([]byte("RFB 003.008\n"))
	types := read(int(read(1)[0]))
	if !strings.Contains(string(types), "\x01") {
		t.Fatal("missing private socket authentication type")
	}
	write([]byte{1})
	if binary.BigEndian.Uint32(read(4)) != 0 {
		t.Fatal("RFB authentication failed")
	}
	write([]byte{1})
	header := read(24)
	if binary.BigEndian.Uint16(header[:2]) != 1280 || binary.BigEndian.Uint16(header[2:4]) != 720 {
		t.Fatal("unexpected screen dimensions")
	}
	nameLength := binary.BigEndian.Uint32(header[20:24])
	if nameLength > 1024 {
		t.Fatal("invalid desktop name")
	}
	read(int(nameLength))
	write([]byte{3, 0, 0, 0, 0, 0, 5, 0, 2, 208})
	if read(1)[0] != 0 {
		t.Fatal("missing framebuffer update")
	}
	time.Sleep(2 * time.Second)
	if !session.Running() {
		t.Fatal("browser or virtual screen exited")
	}
	key := func(value uint32) {
		for _, down := range []byte{1, 0} {
			message := []byte{4, down, 0, 0}
			message = binary.BigEndian.AppendUint32(message, value)
			write(message)
		}
	}
	for _, value := range "demo" {
		key(uint32(value))
	}
	key(0xff09)
	for _, value := range "test" {
		key(uint32(value))
	}
	key(0xff0d)
	loggedIn := false
	for attempt := 0; attempt < 50; attempt++ {
		for _, address := range session.URLs(ctx) {
			if strings.Contains(address, "/done?user=demo&password=test") {
				loggedIn = true
			}
		}
		if loggedIn {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !loggedIn {
		t.Fatalf("RFB keyboard login failed; URLs: %v", session.URLs(ctx))
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Dial(ctx); err == nil {
		t.Fatal("closed screen accepted a connection")
	}
}
