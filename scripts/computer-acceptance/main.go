package main

import (
	"context"
	"encoding/json"
	"fennec/internal/board"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

func main() {
	output := flag.String("output", "", "Evidence directory")
	terminal := flag.String("terminal", "fen", "Cloud terminal executable")
	latency := flag.Bool("latency", false, "Open the synthetic key-to-frame probe")
	appendProject := flag.String("append-project", "", "Append a refresh-test message to an existing synthetic acceptance project")
	flag.Parse()
	if *appendProject != "" {
		home, err := os.UserHomeDir()
		if err != nil {
			panic(err)
		}
		store := board.Store{Home: home, Role: "cloud"}
		project, err := store.Project(*appendProject)
		if err != nil || project.Name != "Browser acceptance" || project.Description != "Temporary isolated FEN-559 verification; synthetic credentials only." {
			panic("synthetic acceptance project required")
		}
		if _, err := store.PostMain(project.ID, "owner", "New message during browser preview verification.", true); err != nil {
			panic(err)
		}
		fmt.Println("APPENDED", project.ID)
		return
	}
	if *output == "" {
		panic("output directory required")
	}
	if err := os.MkdirAll(*output, 0700); err != nil {
		panic(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}
	store := board.Store{Home: home, Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Browser acceptance", Key: "VNCT", Description: "Temporary isolated FEN-559 verification; synthetic credentials only."})
	if err != nil {
		panic(err)
	}
	defer store.DeleteProject(project.ID)
	for index := 0; index < 24; index++ {
		if _, err := store.PostMain(project.ID, "owner", fmt.Sprintf("Background scroll verification %02d.\n\nThis message belongs only to the temporary browser acceptance project.", index+1), true); err != nil {
			panic(err)
		}
	}
	var mutex sync.Mutex
	state := map[string]any{"clicked": false, "typed": false, "pasted": false, "signed_in": false}
	mux := http.NewServeMux()
	mux.HandleFunc("/state", func(writer http.ResponseWriter, request *http.Request) {
		mutex.Lock()
		defer mutex.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(state)
	})
	mux.HandleFunc("POST /event", func(writer http.ResponseWriter, request *http.Request) {
		var event map[string]bool
		if json.NewDecoder(http.MaxBytesReader(writer, request.Body, 1024)).Decode(&event) != nil {
			writer.WriteHeader(400)
			return
		}
		mutex.Lock()
		defer mutex.Unlock()
		for _, name := range []string{"clicked", "typed", "pasted"} {
			if event[name] {
				state[name] = true
			}
		}
		writer.WriteHeader(204)
	})
	mux.HandleFunc("POST /login", func(writer http.ResponseWriter, request *http.Request) {
		if request.FormValue("user") != "demo" || request.FormValue("password") != "desktop-paste-ok" {
			http.Error(writer, "Use the synthetic test credentials", 400)
			return
		}
		mutex.Lock()
		state["signed_in"] = true
		mutex.Unlock()
		http.Redirect(writer, request, "/welcome", http.StatusSeeOther)
	})
	mux.HandleFunc("/welcome", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		fmt.Fprint(writer, `<html><body style="font:24px system-ui;padding:80px;background:#f5f6fa"><h1>Signed in</h1><p>Welcome, demo.</p><p>Desktop browser acceptance succeeded.</p></body></html>`)
	})
	mux.HandleFunc("/latency", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		fmt.Fprint(writer, `<!doctype html><html><body style="margin:0;background:#e9edf3;font:24px system-ui"><main style="padding:60px"><h1>Remote input verification</h1><p>Synthetic text only. Nothing is submitted.</p><input autofocus id="input" style="font:28px system-ui;width:600px;height:52px"><p><a href="#" style="cursor:pointer">Hover this link</a></p><div id="marker" style="position:fixed;left:8px;bottom:8px;width:48px;height:48px;background:black"></div></main><script>let count=0;document.querySelector('input').addEventListener('input',()=>{document.querySelector('#marker').style.background=++count%2?'white':'black'});</script></body></html>`)
	})
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		fmt.Fprint(writer, page)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer server.Close()
	url := "http://" + listener.Addr().String()
	if *latency {
		url += "/latency"
	}
	result, err := exec.Command(*terminal, "computer", "start", project.ID, url, "Sign in to continue").Output()
	if err != nil {
		panic(err)
	}
	var browser map[string]any
	if err := json.Unmarshal(result, &browser); err != nil {
		panic(err)
	}
	id := browser["id"].(string)
	defer exec.Command(*terminal, "computer", "done", id).Run()
	metadata := map[string]any{"project": project.ID, "browser": id, "url": url, "message": browser["message"], "started": time.Now().UTC().Format(time.RFC3339)}
	data, _ := json.MarshalIndent(metadata, "", "  ")
	if err := os.WriteFile(filepath.Join(*output, "session.json"), data, 0600); err != nil {
		panic(err)
	}
	fmt.Println(string(data))
	<-ctx.Done()
	mutex.Lock()
	defer mutex.Unlock()
	data, _ = json.MarshalIndent(state, "", "  ")
	os.WriteFile(filepath.Join(*output, "website-final.json"), data, 0600)
}

const page = `<!doctype html><html><head><meta charset="utf-8"><style>
body{margin:0;background:#f5f6fa;color:#20232a;font:20px system-ui}main{width:620px;margin:32px auto;background:white;border-radius:16px;padding:32px}h1{margin:0 0 12px}label{display:block;margin:14px 0 5px}input{box-sizing:border-box;width:100%;padding:10px;border:1px solid #bbb;border-radius:7px;font:22px system-ui}button{padding:10px 20px;border:0;border-radius:8px;font:20px system-ui;background:#e9edf4;color:#20232a;cursor:pointer}.status{font-size:16px;color:#416b4b;min-height:24px}button[type=submit]{margin-top:18px;background:#20232a;color:white}
</style></head><body><main><h1>Browser sign-in check</h1><p>Synthetic account, isolated background window.</p><button id="click" type="button">Check click</button><p class="status" id="click-status">Waiting for click</p><form method="post" action="/login"><label for="user">Username</label><input id="user" name="user" autocomplete="off"><label for="password">Access code</label><input id="password" name="password" type="password" autocomplete="off"><p class="status" id="input-status">Waiting for typing and paste</p><button type="submit">Sign in</button></form></main><script>
const report=event=>fetch('/event',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(event)});
document.getElementById('click').onclick=()=>{document.getElementById('click-status').textContent='Click received';report({clicked:true})};
const user=document.getElementById('user'),password=document.getElementById('password');
const update=()=>{const typed=user.value==='demo',pasted=password.value==='desktop-paste-ok';document.getElementById('input-status').textContent=(typed?'Typing received':'Waiting for typing')+' · '+(pasted?'Paste received':'Waiting for paste');report({typed,pasted})};
user.oninput=update;password.oninput=update;
</script></body></html>`
