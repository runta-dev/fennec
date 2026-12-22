import { readFile, writeFile, rename, mkdir } from "node:fs/promises";
import { existsSync } from "node:fs";
import { homedir } from "node:os";
import { join, dirname } from "node:path";
const args = process.argv.slice(2);
const action = args.find(value => !value.startsWith("-")) || "read";
const flag = (name: string, fallback = "") => { const index = args.indexOf("--" + name); return index < 0 ? fallback : args[index + 1] || fallback; };
const has = (name: string) => args.includes("--" + name);
const home = homedir();
async function text(path: string) { return readFile(path.replace(/^~\//, home + "/"), "utf8"); }
async function config(path: string): Promise<any> { try { return JSON.parse(await text(path)); } catch (error: any) { if (error.code === "ENOENT") return {}; throw Error("Cannot parse credential configuration"); } }
async function atomic(path: string, value: string) { await mkdir(dirname(path), {recursive:true, mode:0o700}); const temporary = path + "." + process.pid + ".tmp"; await writeFile(temporary, value, {mode:0o600}); await rename(temporary, path); }
function required(value: string, label: string) { if (!value) throw Error("Missing " + label + "; see SKILL.md credential setup"); return value; }
function confirm() { if (!has("confirm")) throw Error("Writes require --confirm and prior user authorization"); }
async function body() { const path=required(flag("body"), "--body JSON file (or - for stdin)"); return JSON.parse(path === "-" ? await Bun.stdin.text() : await text(path)); }
async function request(url: string, init: RequestInit = {}): Promise<any> {
  const response = await fetch(url, {...init, redirect:"error", signal:AbortSignal.timeout(45000)});
  const raw = await response.text();
  if (!response.ok) throw Error("Service returned HTTP " + response.status + (response.status === 401 || response.status === 403 ? "; verify authentication and resource permissions" : ""));
  if (!raw) return {ok:true};
  try { return JSON.parse(raw); } catch { throw Error("Service returned a non-JSON response"); }
}
function summarize(value: any): any {
  if (Array.isArray(value)) return {items:value.length};
  if (value && typeof value === "object") { const result:any={fields:Object.keys(value)}; for (const [key,item] of Object.entries(value)) { if (Array.isArray(item)) result[key]={items:item.length}; else if (["authenticated","count","total","rows","has_more","tool_count","character_count","status","dataset","environment"].includes(key)) result[key]=item; } return result; }
  return {type:typeof value};
}
function output(value:any) { console.log(JSON.stringify(has("summary") ? {ok:true,service:SERVICE,operation:action,summary:summarize(value)} : value, null,2)); }
const jsonHeaders = (token:string, extra:Record<string,string>={}) => ({Authorization:"Bearer "+token,"Content-Type":"application/json",...extra});

const SERVICE="google-account";

class CDP {
  socket: WebSocket; sequence=0; pending=new Map<number,any>();
  constructor(url:string) { this.socket=new WebSocket(url); this.socket.onmessage=event=>{const value=JSON.parse(String(event.data)); const wait=this.pending.get(value.id); if(wait){clearTimeout(wait.timer);this.pending.delete(value.id);value.error?wait.reject(Error("Browser protocol error")):wait.resolve(value.result);}}; this.socket.onclose=()=>{for(const wait of this.pending.values()){clearTimeout(wait.timer);wait.reject(Error("Browser connection closed"));}this.pending.clear();}; }
  async ready() { if(this.socket.readyState===WebSocket.OPEN)return; await new Promise<void>((resolve,reject)=>{const timer=setTimeout(()=>reject(Error("Browser connection timed out")),10000);this.socket.addEventListener("open",()=>{clearTimeout(timer);resolve();},{once:true});this.socket.addEventListener("error",()=>{clearTimeout(timer);reject(Error("Browser connection failed"));},{once:true});}); }
  call(method:string,params:any={},sessionId?:string):Promise<any> { return new Promise((resolve,reject)=>{const id=++this.sequence;const timer=setTimeout(()=>{this.pending.delete(id);reject(Error("Browser operation timed out"));},30000);this.pending.set(id,{resolve,reject,timer});this.socket.send(JSON.stringify({id,method,params,...(sessionId?{sessionId}:{})}));}); }
  close(){this.socket.close();}
}
async function endpoint() {
  if(process.env.BROWSER_CDP_URL) {const endpoint=new URL(process.env.BROWSER_CDP_URL);if(!["127.0.0.1","localhost","[::1]"].includes(endpoint.hostname))throw Error("Browser CDP must be local; use an authenticated tunnel");if(endpoint.protocol==="ws:")return endpoint.href;const version=await request(new URL("/json/version",endpoint).href);return version.webSocketDebuggerUrl;}
  const profile=process.env.BROWSER_PROFILE || join("/var/lib/fennec-browser/.fennec-computer/profile");
  let lines:string[];try{lines=(await text(join(profile,"DevToolsActivePort"))).trim().split("\n");}catch{throw Error("Set BROWSER_CDP_URL or BROWSER_PROFILE for an existing signed-in Chromium session");}
  return "ws://127.0.0.1:"+Number(lines[0])+lines[1];
}
async function wakeBrowserEndpoint(): Promise<string> {
  const sock=join(home,".fen/computer/service.sock");
  try { const response=await fetch("http://computer.fennec/cdp",{unix:sock,signal:AbortSignal.timeout(20000)} as any); if(response.ok){const info:any=await response.json(); if(info?.ws_url)return info.ws_url;} } catch {}
  const server=join(home,".local/fennec/bin/fennec-server");
  const bin=existsSync(server)?server:join(home,".local/fennec/bin/fennec-terminal");
  try { const proc=Bun.spawnSync([bin,"computer","cdp"],{stdout:"pipe",stderr:"ignore",timeout:25000}); if(proc.exitCode===0){const info=JSON.parse(new TextDecoder().decode(proc.stdout)); if(info?.ws_url)return info.ws_url;} } catch {}
  return "";
}
async function connectCDP(): Promise<CDP> {
  let firstError:any;
  try { const cdp=new CDP(await endpoint()); await cdp.ready(); return cdp; } catch (error) { firstError=error; }
  if(!process.env.BROWSER_CDP_URL) { const fresh=await wakeBrowserEndpoint(); if(fresh){const cdp=new CDP(fresh); await cdp.ready(); return cdp;} }
  throw firstError;
}
async function browserPage(url:string, operation:(evalJS:(source:string)=>Promise<any>, cdp:CDP, session:string)=>Promise<any>) {
  const cdp=await connectCDP();let target="";
  try { const created=await cdp.call("Target.createTarget",{url:"about:blank",background:true});target=created.targetId;const attached=await cdp.call("Target.attachToTarget",{targetId:target,flatten:true});const session=attached.sessionId;
    const evalJS=async(source:string)=>{const reply=await cdp.call("Runtime.evaluate",{expression:source,awaitPromise:true,returnByValue:true},session);if(reply.exceptionDetails)throw Error("Browser page operation failed");return reply.result?.value;};
    await cdp.call("Page.navigate",{url},session);
    for(let attempt=0;attempt<40;attempt++){await Bun.sleep(500);if(await evalJS("document.readyState === 'complete' && location.href !== 'about:blank'"))break;}
    return await operation(evalJS,cdp,session);
  } finally {if(target)await cdp.call("Target.closeTarget",{targetId:target}).catch(()=>{});cdp.close();}
}
async function browserRead(url:string, expectedHost:string) {
  return browserPage(url,async evalJS=>{
    for(let attempt=0;attempt<30;attempt++){const page=await evalJS("({host:location.hostname,path:location.pathname,title:document.title,text:document.body?.innerText||''})");
      if(page.host!==expectedHost || /\/(login|signin|sign_in|auth|register)(\/|$)/i.test(page.path))throw Error("Browser session needs sign-in for "+expectedHost);
      if(page.text.trim().length>80 && !/^(loading|please wait)[.\s]*$/i.test(page.text.trim()))return {authenticated:true,title:page.title,text:page.text.slice(0,30000),character_count:page.text.length};await Bun.sleep(500);
    }throw Error("Authenticated service page did not finish loading");
  });
}

async function main(){if(!["read","status","refresh","monitor"].includes(action))throw Error("Commands: read, status, refresh. Browser navigation refreshes session cookies; account settings are not modified.");return browserRead("https://myaccount.google.com/","myaccount.google.com");}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else { const result=await main(); if(action==="monitor")console.log(JSON.stringify({ok:true,authenticated:result.authenticated})); else output(result); } } catch (error: any) { if(action==="monitor"&&!has("shadow")&&String(error.message).includes("Browser session needs sign-in")){console.log(JSON.stringify({fire:"Google login expired",key:"browser-keepalive-google-"+new Date().toISOString().slice(0,10),link:"https://accounts.google.com/",detail:"Restore the existing account session through the supported sign-in flow."}));}else {console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; } }
