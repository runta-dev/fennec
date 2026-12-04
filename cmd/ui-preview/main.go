// ui-preview serves the actual bundled UI with isolated display fixtures.
// It never connects to the daemon or modifies account/cloud preferences.
package main

import (
	"context"
	"encoding/json"
	"fennec/internal/browserterminal"
	"fennec/internal/localization"
	"fennec/internal/terminalstream"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	root := flag.String("ui", "native/macos/UI", "UI source directory")
	address := flag.String("listen", "127.0.0.1:0", "loopback listener")
	flag.Parse()
	absolute, err := filepath.Abs(*root)
	if err != nil {
		panic(err)
	}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		panic(err)
	}
	if tcp, ok := listener.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
		listener.Close()
		panic("preview must bind loopback")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/locale-data.js", func(w http.ResponseWriter, r *http.Request) {
		raw, err := os.ReadFile(filepath.Join(absolute, "translations.json"))
		if err != nil {
			http.Error(w, "Catalog unavailable", 500)
			return
		}
		catalog, err := localization.Decode(raw)
		if err != nil {
			http.Error(w, "Catalog invalid", 500)
			return
		}
		data, _ := json.Marshal(catalog.Messages)
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "window.FennecMessages = %s;", data)
	})
	terminals := &browserterminal.Server{}
	defer terminals.Close()
	mux.HandleFunc("/preview-login", func(w http.ResponseWriter, r *http.Request) {
		agent := r.URL.Query().Get("agent")
		if !map[string]bool{"codex": true, "claude": true, "pi": true, "kimi": true}[agent] {
			http.Error(w, "Unknown preview agent", 400)
			return
		}
		url, err := terminals.URL(context.Background(), "preview-login", func(ctx context.Context) (net.Conn, string, error) {
			client, fixture := net.Pipe()
			go func() {
				defer fixture.Close()
				decoder := json.NewDecoder(fixture)
				encoder := json.NewEncoder(fixture)
				var frame terminalstream.Frame
				if decoder.Decode(&frame) != nil {
					return
				}
				if encoder.Encode(terminalstream.Frame{Type: "receipt", ID: "preview"}) != nil {
					return
				}
				message := "Fennec browser sign-in preview\r\n\r\nThis is a layout preview, not a live authentication session\r\nNo account or cloud settings are changed\r\n"
				if encoder.Encode(terminalstream.Frame{Type: "data", ID: "preview", Data: []byte(message)}) != nil {
					return
				}
				for decoder.Decode(&frame) == nil {
					if frame.Type == "input" {
						if encoder.Encode(terminalstream.Frame{Type: "input_credit", ID: "preview", Bytes: len(frame.Data)}) != nil {
							return
						}
					}
				}
			}()
			return client, "preview", nil
		}, func() browserterminal.Metadata {
			return browserterminal.Metadata{Title: "Sign in preview — " + agent, Icon: "/icons/fennec.svg"}
		})
		if err != nil {
			http.Error(w, "Preview unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"url": url})
	})
	files := http.FileServer(http.Dir(absolute))
	mux.HandleFunc("/preview-bridge.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		fmt.Fprint(w, bridge)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			files.ServeHTTP(w, r)
			return
		}
		raw, err := os.ReadFile(filepath.Join(absolute, "index.html"))
		if err != nil {
			http.Error(w, "UI source unavailable", 500)
			return
		}
		html := strings.Replace(string(raw), "<head>", `<head><script src="/preview-bridge.js"></script><style>html{background:#dedfe4;min-height:100vh;padding:20px;display:flex;align-items:center;justify-content:center}body{width:440px;max-width:calc(100vw - 40px);height:470px;border:1px solid #bdbec5;border-radius:12px;overflow:hidden;box-shadow:0 8px 30px #0002}</style>`, 1)
		html = strings.Replace(html, "script-src 'self';", "script-src 'self'; connect-src 'self';", 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, html)
	})
	fmt.Printf("Fennec development preview: http://%s\n", listener.Addr())
	server := http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := server.Serve(listener); err != nil {
		panic(err)
	}
}

const bridge = `
const previewAgents=[
 {id:'codex-desktop',name:'ChatGPT / Codex Desktop',icon:'chatgpt.svg',installed:true,cloudSupported:true},
 {id:'codex',name:'Codex CLI',icon:'codex-color.svg',installed:true,cloudSupported:true},
 {id:'claude',name:'Claude Code',icon:'claudecode-color.svg',installed:true,cloudSupported:true},
 {id:'pi',name:'Pi',icon:'pi.svg',installed:true,cloudSupported:true},
 {id:'kimi',name:'Kimi Code',icon:'kimi-color.svg',installed:true,cloudSupported:true},
 {id:'claude-desktop',name:'Claude Desktop',icon:'claude-color.svg',installed:false,cloudSupported:false},
 {id:'opencode',name:'OpenCode',icon:'opencode.svg',installed:false,cloudSupported:false}];
const nowMS=Date.now();
let previewAuditEntries=[
 {id:'aud-1',timestamp_ms:nowMS-45000,kind:'exec',command:'cat ~/.ssh/id_ed25519',workdir:'/Users/developer/repos/fennec',sandbox_mode:'workspace',network_allowed:false,decision:'sandbox_blocked',blocked:true,exit_code:1,duration_ms:9,detail:'sandbox-exec: /Users/developer/.ssh/id_ed25519: Operation not permitted'},
 {id:'aud-2',timestamp_ms:nowMS-240000,kind:'exec',command:'OPENAI_API_KEY=[REDACTED] go test -race ./internal/sandbox',workdir:'/Users/developer/repos/fennec',sandbox_mode:'workspace',network_allowed:false,decision:'auto_sandbox',blocked:false,exit_code:0,duration_ms:142},
 {id:'aud-3',timestamp_ms:nowMS-1800000,kind:'exec',command:'cp hook.sh .git/hooks/pre-commit',workdir:'/Users/developer/repos/fennec',sandbox_mode:'workspace',network_allowed:false,decision:'sandbox_blocked',blocked:true,exit_code:1,duration_ms:6,detail:'sandbox-exec: .git/hooks/pre-commit: Operation not permitted'},
 {id:'aud-4',timestamp_ms:nowMS-7200000,kind:'sftp',command:'sftp-server (workspace)',workdir:'/Users/developer/repos/sandbox-demo',sandbox_mode:'workspace',network_allowed:false,decision:'auto_sandbox',blocked:false,exit_code:0,duration_ms:38},
 {id:'aud-5',timestamp_ms:nowMS-93600000,kind:'tcp_forward',command:'tcp-forward 127.0.0.1:5432',sandbox_mode:'workspace',network_allowed:false,decision:'user_approved',blocked:false,exit_code:0,duration_ms:19}
];
const computeAuditSummary=()=>({total_7d:previewAuditEntries.length,today_count:Math.min(previewAuditEntries.length,4),blocked_7d:previewAuditEntries.filter(e=>e.blocked).length,retention_days:7,latest_ms:Math.max(0,...previewAuditEntries.map(e=>e.timestamp_ms||0))});
let previewPrefs={magpie:false,theme:'light',language:'en-US',sandbox_mode:'workspace',sandbox_network:false,sandbox_roots:['/Users/developer/repos/sandbox-demo'],effective_sandbox_roots:['/Users/developer/repos/fennec','/Users/developer/repos/sandbox-demo'],auto_access_granted:true,audit_summary:computeAuditSummary(),initialized:true,telemetry:true,telemetry_install_id:'3f1c2b9e-8a4d-4c1e-9f2a-6b7c8d9e0f1a'};
let previewUpdate={state:'latest',current:'0.2.11121023',latest:'0.2.11121023'};
const previewCloud=new Set(['claude','codex','pi']);
const previewRoutes=()=>previewAgents.slice(0,3).map(a=>({agent:a.id,status:a.id==='codex'?'configured':'credentials_required',model:'codex/gpt-preview'}));
// Settings › Cloud computer export/import (THI-188): a simulated job.
const previewManifest={format:'fennec-cloud-archive',version:1,created:new Date(nowMS-86400000).toISOString(),source_home:'/root',sessions:true,counts:{projects:4,requests:169,events:5120,attachments:38,knowledge:64,sessions:2226,launches:2200,bytes:712000000}};
let previewJob={state:'idle'};let previewJobTimer=null;
const previewArchive=message=>{
 const q=new URLSearchParams(location.search);const step=(kind,total,finish)=>{previewJob={kind,state:'running',bytes:0,total,manifest:previewManifest,started:new Date().toISOString()};clearInterval(previewJobTimer);if(q.get('archive_hold'))previewJob.bytes=Math.round(total*0.42);else previewJobTimer=setInterval(()=>{previewJob.bytes=Math.min(total,previewJob.bytes+total/6);if(previewJob.bytes>=total){clearInterval(previewJobTimer);setTimeout(()=>{previewJob=finish(previewJob)},600)}},300);return previewJob;};
 if(message==='archive-status')queueMicrotask(()=>window.renderArchiveStatus({...previewJob}));
 if(message==='archive-plan')setTimeout(()=>window.renderArchivePlan(q.get('archive_plan')==='none'?null:{all:previewManifest,projects:{...previewManifest,sessions:false,counts:{...previewManifest.counts,sessions:0,launches:0,bytes:21400000}}}),400);
 if(message.startsWith('archive-export:'))queueMicrotask(()=>window.renderArchiveStatus({...step('export',message.endsWith('sessions')?712000000:21400000,j=>({...j,state:'done',path:'/Users/developer/.config/fennec/exports/fennec-20261125-101500.fenarchive',name:'fennec-20261125-101500.fenarchive'}))}));
 if(message==='archive-import')queueMicrotask(()=>window.renderArchiveStatus({...step('import',698000000,j=>({...j,state:'done',result:{manifest:previewManifest,requests_added:169,requests_existing:0,sessions_restored:2226,knowledge_added:62,knowledge_conflicts:['this/architecture/a.md','this/runbooks/b.md']}}))}));
 if(message==='archive-cancel'){clearInterval(previewJobTimer);previewJob={...previewJob,state:'cancelled'};queueMicrotask(()=>window.renderArchiveStatus({...previewJob}));}
 if(message==='archive-choose'){window.renderArchiveInspect('reading');setTimeout(()=>window.renderArchiveInspect('ok','fennec-20261124-183000.fenarchive',previewManifest),300);}
 if(message==='archive-save')setTimeout(()=>window.renderArchiveSaved('saved'),300);
};
window.webkit={messageHandlers:{fennec:{postMessage(message){
 if(typeof message!=='string')return;
 const colon=message.indexOf(':');const action=colon<0?message:message.slice(0,colon);let p={};try{p=JSON.parse(message.slice(colon+1))}catch{}
 if(message==='byoc-key')queueMicrotask(()=>window.renderBYOCKey({device_key:'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE2r0BSzk7ru9MVrZQ6jZnfdNnL7bpBuu8ilmgEqvPCw Fennec self-hosted cloud computer'}));
 if(message==='byoc-status')queueMicrotask(()=>window.renderBYOCStatus({paired:false,job:window.previewBYOCJob}));
 if(action==='byoc-start'){const fail=new URLSearchParams(location.search).get('byoc_fail');window.previewBYOCJob={id:1,kind:p.mode,stage:p.mode==='deploy'?'deploying':'pairing',target:p.target};queueMicrotask(()=>window.renderBYOCStatus({paired:false,job:window.previewBYOCJob}));if(fail)setTimeout(()=>{window.previewBYOCJob={...window.previewBYOCJob,stage:'failed',error_code:fail};},400);}
 if(message==='load-billing'&&new URLSearchParams(location.search).get('principal')==='byoc'){queueMicrotask(()=>{window.renderSelfHosted({paired:true,active:true,machine_id:'0b9f6c1e-3d2a-4c5b-9e8f-7a6b5c4d3e2f',host:'203.0.113.10',port:2222,user:'fennec',host_key_fingerprint:'SHA256:40c0s+8Rpk6DBjYuu3WvSj78ZJ1vBiAA6LtHI+Bud/Q'});window.renderRuntimeMetrics({ready:true,cpu_percent:3.2,vcpus:8,disk_used_bytes:21474836480,disk_total_bytes:107374182400,memory_used_mib:1840,memory_used_bytes:1929379840,memory_max_mib:32768,net_tx_bytes:1310720,net_rx_bytes:474685440,net_tx_bps:320,net_rx_bps:440});});return;}
 // Tailscale (FEN-104): ?tailnet=running (default) | off | blocked | browser | installing.
 if(message==='tailnet-status'||message==='tailnet-login'||message==='tailnet-logout'||action==='tailnet-remove'||(message==='load-metrics')){const q=new URLSearchParams(location.search);let mode=q.get('tailnet')||'running';if(message==='tailnet-login')mode='installing';if(message==='tailnet-logout')mode='off';const key='ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGq8n1x0v3T0b4m1Xb9rWwq3Jr0d2e5f6a7b8c9d0e1f fennec-cloud-tailnet';const line='from="100.64.0.0/10,fd7a:115c:a1e0::/48" '+key;const base={installed:mode!=='off',version:'1.104.7',devices:[],local_user:'developer'};const running={...base,state:'running',user:'developer@example.com',tailnet:'developer@example.com',this_device:'nMac',public_key:key,commands:{posix:"mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys && { grep -qF 'AAAAC3NzaC1lZDI1NTE5AAAAIGq8n1x0v3T0b4m1Xb9rWwq3Jr0d2e5f6a7b8c9d0e1f' ~/.ssh/authorized_keys || echo '"+line+"' >> ~/.ssh/authorized_keys; }",windows:"$k='"+line+"'; Add-Content $HOME\\.ssh\\authorized_keys $k"},self:{id:'nSelf',name:'fennec-cloud',dns_name:'fennec-cloud.tail1234.ts.net',os:'linux',online:true,ips:['100.88.12.4','fd7a:115c:a1e0::4']},devices:[{id:'nMac',name:'developers-macbook-pro',dns_name:'developers-macbook-pro.tail1234.ts.net',os:'macOS',online:true,ips:['100.88.12.7'],computer:{id:'nMac',name:'developers-macbook-pro',alias:'developers-macbook-pro',host:'100.88.12.7',user:'developer',added_at:1,metrics:{os_name:'macOS',os_version:'26.1',cpu_count:14,cpu_percent:11.4,memory_total_bytes:51539607552,memory_used_bytes:30064771072,disk_total_bytes:994662584320,disk_used_bytes:612032839680}}},{id:'nBox',name:'build-box',dns_name:'build-box.tail1234.ts.net',os:'linux',online:true,ips:['100.88.12.9'],computer:{id:'nBox',name:'build-box',alias:'build-box',host:'100.88.12.9',user:'root',added_at:2,in_use:['FEN-771'],metrics:{os_name:'Ubuntu',os_version:'24.04',cpu_count:32,cpu_percent:63.2,memory_total_bytes:137438953472,memory_used_bytes:52613349376,disk_total_bytes:1999999999999,disk_used_bytes:820000000000}}},{id:'nAir',name:'studio-air',dns_name:'studio-air.tail1234.ts.net',os:'macOS',online:true,ips:['100.88.12.11']},{id:'nTs',name:'gpu-box',dns_name:'gpu-box.tail1234.ts.net',os:'linux',online:true,ips:['100.88.12.30'],tailscale_ssh:true},{id:'nWin',name:'gaming-pc',dns_name:'gaming-pc.tail1234.ts.net',os:'windows',online:true,ips:['100.88.12.15']},{id:'nPhone',name:'iphone-15',os:'iOS',online:false,ips:['100.88.12.20'],last_seen:'2026-11-26T08:00:00Z'}]};const states={running,off:{...base,state:'not_installed'},installing:{...base,installed:false,state:'installing'},browser:{...base,state:'needs_login',auth_url:'https://login.tailscale.com/a/abc123'},blocked:{...base,state:'needs_login',error:'network_blocked',detail:'register request: Post "https://controlplane.tailscale.com/machine/register": all connection attempts failed (HTTPS: unexpected HTTP response: 400 Bad Request)'}};queueMicrotask(()=>window.renderTailnet?.(states[mode]||running));}
 if(action==='tailnet-add'){setTimeout(()=>window.renderTailnetAdded?.(p.id==='nTs'?{id:p.id,name:'gpu-box',online:true,computer:{id:p.id,user:p.user,error:'ssh_check',check_url:'https://login.tailscale.com/a/abc123'}}:p.user==='root'?{id:p.id,name:'studio-air',online:true,computer:{id:p.id,user:p.user,error:'auth_failed'}}:{id:p.id,name:'studio-air',online:true,computer:{id:p.id,alias:'studio-air',user:p.user,metrics:{os_name:'macOS'}}}),500);}
 if(message==='load-metrics'){let cpu=0;queueMicrotask(()=>{for(let i=0;i<24;i++){cpu=8+12*Math.abs(Math.sin(i/3));window.renderHostMetrics({name:'Developer’s MacBook Pro',os_name:'macOS',os_version:'26.1',chip:'Apple M4 Pro',cpu_count:14,memory_total_bytes:51539607552,memory_used_bytes:30064771072+i*90000000,cpu_percent:cpu,disk_used_bytes:612032839680,disk_total_bytes:994662584320});}});}
 if(message==='load-billing'||message==='load-metrics'){const q=new URLSearchParams(location.search);const mode=q.get('billing');const rt=q.get('rt');queueMicrotask(()=>{window.renderBilling(mode==='reauth'?{reauth_required:true}:mode==='web_only'?{web_only:true}:mode==='offline'?{offline:true}:mode==='plan'?{currency:'USD',balance:0,spend:412,cpu:'10.00 vCPU-h',memory:'20.00 GiB-h',disk:'100.00 GiB-h',plan:'starter',plan_cancel_at_period_end:false,plan_period_end:'2026-12-28T12:00:00Z',plan_allowances:[{resource:'cpu',unit:'vCPU-h',included:'6000',remaining:'5990'},{resource:'memory',unit:'GiB-h',included:'12000',remaining:'11980'},{resource:'storage',unit:'GiB-h',included:'75000',remaining:'74900'}]}:mode==='no_plan'?{currency:'USD',balance:0,spend:5000,cpu:'0.00 vCPU-h',memory:'0.00 GiB-h',disk:'0.00 GiB-h',plan:'',plan_allowances:[]}:{currency:'USD',balance:5000,spend:0,cpu:'0.00 vCPU-h',memory:'0.00 GiB-h',disk:'0.00 GiB-h'});window.renderRuntimeMetrics(rt==='not_created'?{ready:false,status:'not_created'}:rt==='billing_restricted'?{ready:false,status:'billing_restricted'}:rt==='burst'?{ready:mode!=='offline',cpu_percent:78.4,cpu_history:[3,5,4,18,42,68,84,76,61,72,89,81,64,58,74,86,79,65,71,83,77,69,74,78.4],mem_history:[420,450,580,1120,2480,4100,5620,6480,6390,6820,7410,7680,7520,7390,7840,8210,8150,7960,8040,8320,8490,8410,8520,8600],vcpus:2,disk_used_bytes:12884901888,disk_total_bytes:34359738368,memory_used_mib:8600,memory_current_mib:10240,memory_min_mib:4096,memory_max_mib:16384,net_tx_bytes:28311552,net_rx_bytes:912261120,net_tx_bps:524288,net_rx_bps:2097152}:{ready:mode!=='offline',cpu_percent:0.5,cpu_history:[0.22,0.38,0.19,0.52,0.44,0.28,0.64,0.49,0.31,0.24,0.58,0.71,0.42,0.29,0.36,0.61,0.45,0.27,0.33,0.56,0.41,0.34,0.62,0.5],mem_history:[379.08,379.14,379.11,379.22,379.19,379.12,379.28,379.34,379.26,379.18,379.21,379.37,379.31,379.24,379.19,379.29,379.35,379.27,379.22,379.33,379.39,379.31,379.28,379.34],vcpus:2,disk_used_bytes:8589934592,disk_total_bytes:34359738368,memory_used_mib:379,memory_used_bytes:397767475,memory_current_mib:4096,memory_min_mib:4096,memory_max_mib:16384,net_tx_bytes:1310720,net_rx_bytes:474685440,net_tx_bps:320,net_rx_bps:440});});}
 if(message==='update-check'){previewUpdate={...previewUpdate,state:'checking'};queueMicrotask(()=>window.renderUpdateState(previewUpdate));setTimeout(()=>{previewUpdate={state:'ready',current:'0.2.11121023',latest:'0.2.11121230',notes:'### Features\n- Magpie-style background auto updater\n### Improvements\n- Zero-interruption cloud session continuity'};window.renderUpdateState(previewUpdate);},300);}
 if(message==='pair-device'){let cells='';for(let y=0;y<25;y++)for(let x=0;x<25;x++){const fx=x%18,fy=y%18,finder=(x<7&&y<7)||(x>17&&y<7)||(x<7&&y>17);if(finder?(fx===0||fx===6||fy===0||fy===6||(fx>1&&fx<5&&fy>1&&fy<5)):((x*7+y*13+x*y)%3===0))cells+='<rect x="'+x+'" y="'+y+'" width="1" height="1"/>';}const qr='data:image/svg+xml,'+encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 25 25">'+cells+'</svg>');setTimeout(()=>window.renderPairing(new URLSearchParams(location.search).get('pairing')==='limited'?{error:'[[i18n:ui.pairing_rate_limited]]'}:{qr:qr,expires_at:new Date(Date.now()+900000).toISOString()}),300);}
 if(message==='update-download'){previewUpdate={...previewUpdate,state:'downloading',done:12500000,total:20000000,speed:4200000};queueMicrotask(()=>window.renderUpdateState(previewUpdate));setTimeout(()=>{previewUpdate={...previewUpdate,state:'ready'};window.renderUpdateState(previewUpdate);},400);}
 if(message==='update-install'){setTimeout(()=>{previewUpdate={state:'latest',current:previewUpdate.latest||'0.2.11121230'};window.renderUpdateState(previewUpdate);},400);}
 if(message==='pick-sandbox-root'){queueMicrotask(()=>window.renderPickedSandboxRoot?.('/Users/developer/repos/extra-workspace'));}
 if(message==='clear-trust'){previewPrefs={...previewPrefs,auto_access_granted:false};queueMicrotask(()=>{window.renderTrustResult?.(true);window.renderPreferences(previewPrefs);});}
 if(message==='audit-clear'){previewAuditEntries=[];previewPrefs={...previewPrefs,audit_summary:computeAuditSummary()};queueMicrotask(()=>{window.renderAuditLog?.({summary:previewPrefs.audit_summary,entries:[]});window.renderPreferences(previewPrefs);});}
 if(action==='audit-list'){const flt=p.filter||'all';const rows=previewAuditEntries.filter(e=>flt==='blocked'?e.blocked:flt==='approved'?!e.blocked:true);queueMicrotask(()=>window.renderAuditLog?.({summary:computeAuditSummary(),entries:rows}));}
 if(action==='copy-attach')queueMicrotask(()=>window.renderAttachCopyResult(p.session_id,true));
 if(action==='get-agent-account')queueMicrotask(()=>window.renderNativeAccount({agent:p.agent,location:p.location,status:p.agent==='codex'?'signed_in':'signed_out',accounts:p.agent==='codex'?[{provider:'openai',email:'developer@example.com',subscription:'ChatGPT Pro',auth_type:'oauth'}]:[]}));
 if(action==='agent-account-logout')queueMicrotask(()=>window.renderNativeAccount({agent:p.agent,location:p.location,status:'signed_out',accounts:[]}));
 if(action==='agent-account-cloud-sign-in')queueMicrotask(()=>window.renderNativeAccount({agent:p.agent,location:'cloud',status:'signed_in',accounts:[{provider:'openai',email:'developer@example.com',subscription:'ChatGPT Pro',auth_type:'oauth'}]}));
 if(action==='get-model' && p.agent!=='codex')queueMicrotask(()=>window.renderNativeModels({agent:p.agent,model:'',models:[{id:'',name:'Default'}]}));
 if(action==='get-model' && p.agent==='codex')queueMicrotask(()=>window.renderNativeModels({agent:p.agent,model:'gpt-preview',effort:'low',models:[{id:'',name:'Default'},{id:'gpt-preview',name:'GPT Preview',efforts:['low','medium','high','xhigh','max']}]}));
 if(action==='settings'){if('auto_update' in p)previewPrefs.no_auto_update=!p.auto_update;if('update_skip' in p)previewPrefs.update_skip=p.update_skip;if('environment' in p){previewPrefs.environment=p.environment;previewPrefs.api_endpoint=p.environment==='integration'?'https://api.runta.xyz':p.environment==='production'?'https://api.runta.com':p.environment;previewPrefs.ssh_host=p.environment==='integration'?'ssh.runta.xyz':'ssh.runta.com';}if('ssh_nodelay' in p)previewPrefs.ssh_nodelay=p.ssh_nodelay;if('sandbox_roots' in p){const synced=['/Users/developer/repos/fennec'];previewPrefs.effective_sandbox_roots=[...new Set([...synced,...(p.sandbox_roots||[])])].sort();}previewPrefs={...previewPrefs,...p};queueMicrotask(()=>window.renderPreferences(previewPrefs));}
 if(action==='toggle-takeover'){const agent=message.slice(colon+1);previewCloud.has(agent)?previewCloud.delete(agent):previewCloud.add(agent);queueMicrotask(()=>window.renderTakeover({agents:[...previewCloud],activeAgents:[...previewCloud],selectionKnown:true}));}
 if(action==='select-model')setTimeout(()=>{window.renderNativeModels({agent:p.agent,model:p.model,effort:p.effort||'low',models:[{id:'gpt-preview',name:'GPT Preview',efforts:['low','medium','high','xhigh','max']}]});window.renderModelSaving(false)},350);
 if(action==='get-local-model')queueMicrotask(()=>window.renderLocalModel({agent:p.agent,model:'codex/gpt-preview',models:['codex/gpt-preview']}));
 if(action.startsWith('archive-'))previewArchive(message);
 if(action==='start-agent-login'){const tab=window.open('about:blank','_blank');fetch('/preview-login?agent='+encodeURIComponent(p.agent)).then(r=>r.json()).then(value=>{if(tab)tab.location=value.url;window.renderAgentLoginStarted({session_id:'preview'},p.agent)}).catch(()=>{tab?.close();window.renderAgentLoginStarted(null,p.agent)});}
}}}};
window.addEventListener('DOMContentLoaded',()=>{
 document.title='Fennec development preview';
 const params=new URLSearchParams(location.search);
 if(params.get('lang'))previewPrefs.language=params.get('lang');
 if(params.get('theme'))previewPrefs.theme=params.get('theme');
 if(params.get('env'))previewPrefs.environment=params.get('env');
 if(params.get('magpie'))previewPrefs.magpie=true;
 if(params.get('desktop'))previewPrefs.fennec_desktop=params.get('desktop')==='on';
 window.renderFennecDesktopAvailable?.(true);
 const previewSelfHosted=params.get('principal')==='byoc';
 if(params.get('principal')==='signed-out'){window.renderPreferences(previewPrefs);window.renderSignedOut();}else{
 window.renderPreferences(previewPrefs);window.renderAuthorized(previewSelfHosted);}
 window.renderAppVersion('Fennec 0.2.11121023');
 const updateMode=params.get('update');
 if(updateMode==='ready')previewUpdate={state:'ready',current:'0.2.11121023',latest:'0.2.11121230',notes:'### Features\n- Magpie-style quiet update pill and automatic background staging\n- CLI control via \x60fen update\x60 and \x60fen settings auto-update\x60\n### Improvements\n- Cloud agent sessions stay alive across restarts'};
 else if(updateMode==='downloading')previewUpdate={state:'downloading',current:'0.2.11121023',latest:'0.2.11121230',done:12400000,total:20000000,speed:4200000};
 window.renderUpdateState(previewUpdate);
 if(!previewSelfHosted)window.renderProfile('shiqi+fennec@runta.com');
 window.renderAgents(previewAgents);window.renderRouteResults(previewRoutes());
 window.renderTakeover({agents:[...previewCloud],activeAgents:[...previewCloud],selectionKnown:true});
 window.renderModelCatalog(['codex/gpt-6.1-sol','codex/gpt-6-astra','cursor/auto-smart','cursor/grok-4.7@256k','google/gemini-4-argon','zai/glm-5.3-flash','zai/glm-5.3'],[{id:'codex/gpt-6.1-sol',name:'GPT-6.1-Sol',group:'CODEX',provider:'codex'},{id:'codex/gpt-6-astra',name:'GPT-6-Astra',group:'CODEX',provider:'codex'},{id:'cursor/auto-smart',name:'Auto',group:'CURSOR',provider:'cursor',account:'shiqi@runta.com'},{id:'cursor/grok-4.7@256k',name:'Grok 4.7 @ 256k',group:'CURSOR',provider:'cursor',account:'shiqi@runta.com'},{id:'google/gemini-4-argon',name:'Gemini 4 Argon',group:'GOOGLE GEMINI',provider:'google'},{id:'zai/glm-5.3-flash',name:'GLM-5.3-Flash',group:'Z.AI',provider:'zai'},{id:'zai/glm-5.3',name:'GLM-5.3',group:'Z.AI',provider:'zai'}]);
 if(params.get('magpie')==='open'){setTimeout(()=>{document.querySelector('[data-agent="codex"]')?.click();setTimeout(()=>document.querySelector('.agent-model-trigger')?.click(),120);},80);}
 if(params.get('byoc')){setTimeout(()=>{window.openBYOCDialog();if(params.get('byoc')==='pair')document.querySelector('#byoc-dialog [data-mode=pair]')?.click();if(params.get('byoc_target')){document.querySelector('#byoc-target').value=params.get('byoc_target');document.querySelector('#byoc-submit').click();}},300);}
 const scenario=params.get('scenario');
 if(scenario==='offline'){window.renderPreparation({stage:'offline',status:'network_offline'});window.renderSessionRefreshError();document.querySelector('[data-tab="sessions"]')?.click();}
 else if(scenario==='billing'){window.renderPreparation({stage:'failed',status:'billing_restricted'});window.renderSessionRefreshError();document.querySelector('[data-tab="sessions"]')?.click();}
 else if(scenario==='failed'){window.renderPreparation({stage:'failed',status:'runtime_preparation_failed'});window.renderSessionRefreshError();document.querySelector('[data-tab="sessions"]')?.click();}
 else window.renderPreparation({stage:'agents_installed',status:'ready'});
 if(params.get('tab')==='preferences')document.querySelector('#settings')?.click();
 else if(params.get('tab')==='audit'||params.get('tab')==='notifications')document.querySelector('#bell')?.click();
 else if(params.get('tab'))document.querySelector('[data-tab="'+params.get('tab')+'"]')?.click();
 if(params.get('archive')==='export')setTimeout(()=>window.openArchiveExport?.(),100);
 if(params.get('archive')==='import')setTimeout(()=>window.openArchiveImport?.(),100);
 const ob=params.get('onboarding');
 if(ob==='signin'||ob==='setup'||ob==='failed'||ob==='billing')window.showOnboardingPreview?.(ob);
});
`
