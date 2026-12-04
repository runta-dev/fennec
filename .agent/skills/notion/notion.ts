import { readFile, writeFile, rename, mkdir } from "node:fs/promises";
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

const SERVICE="notion";

async function main(){
 const path=process.env.NOTION_CONFIG||join(home,".fen/notion/config.json");const cfg=await config(path);let token=process.env.NOTION_TOKEN||cfg.api_token;
 if(token){
  const route=flag("path",flag("id")?"/pages/"+encodeURIComponent(flag("id")):action==="write"?"/comments":"/search");
  if(!route.startsWith("/")||route.startsWith("//"))throw Error("Invalid Notion API path");
  if(action==="write")confirm();else if(!["read","status"].includes(action))throw Error("Commands: read, write --path /PATH --body FILE --confirm");
  const search=route==="/search";
  return request("https://api.notion.com/v1"+route,{method:action==="write"?flag("method","POST"):search?"POST":"GET",headers:jsonHeaders(token,{"Notion-Version":"2022-06-28"}),...(action==="write"?{body:JSON.stringify(await body())}:search?{body:JSON.stringify({page_size:10,...(flag("query")?{query:flag("query")}:{})})}:{})});
 }
 token=process.env.NOTION_ACCESS_TOKEN||cfg.access_token;
 if(!process.env.NOTION_ACCESS_TOKEN&&(!token||Date.parse(cfg.expires_at||"")<Date.now()+120000)){
  required(cfg.refresh_token,"Notion refresh_token");const meta=await request("https://mcp.notion.com/.well-known/oauth-authorization-server");const url=new URL(meta.token_endpoint);if(url.hostname!=="mcp.notion.com")throw Error("Unexpected Notion OAuth issuer");
  const fresh=await request(url.href,{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",refresh_token:cfg.refresh_token,client_id:required(cfg.client_id,"Notion client_id"),...(cfg.client_secret?{client_secret:cfg.client_secret}:{})})});
  cfg.access_token=fresh.access_token;cfg.refresh_token=fresh.refresh_token||cfg.refresh_token;cfg.expires_at=new Date(Date.now()+fresh.expires_in*1000).toISOString();await atomic(path,JSON.stringify(cfg,null,2));token=cfg.access_token;
 }
 required(token,"NOTION_TOKEN or existing Notion MCP OAuth credentials");let sequence=0,session="";
 async function rpc(method:string,params:any):Promise<any>{const response=await fetch("https://mcp.notion.com/mcp",{method:"POST",redirect:"error",signal:AbortSignal.timeout(45000),headers:jsonHeaders(token,{Accept:"application/json, text/event-stream",...(session?{"Mcp-Session-Id":session}:{})}),body:JSON.stringify({jsonrpc:"2.0",id:++sequence,method,params})});if(!response.ok)throw Error("Notion MCP HTTP "+response.status);session=response.headers.get("mcp-session-id")||session;const raw=await response.text();let result:any;if(raw.trim().startsWith("{"))result=JSON.parse(raw);else{const values=raw.split("\n").filter(line=>line.startsWith("data: ")).map(line=>{try{return JSON.parse(line.slice(6));}catch{return null;}});result=values.find(value=>value?.id===sequence);}if(!result||result.error)throw Error("Notion MCP rejected the operation");return result.result;}
 if(action==="tools")return rpc("tools/list",{});
 if(action==="write"){confirm();const result=await rpc("tools/call",{name:required(flag("tool"),"--tool"),arguments:await body()});if(result.isError)throw Error("Notion tool reported a write error; inspect the service before retrying");return result;}
 if(!["read","status"].includes(action))throw Error("Commands: read [--id URL], tools, write --tool NAME --body FILE --confirm");
 const result=await rpc("tools/call",{name:flag("id")?"notion-fetch":"notion-search",arguments:flag("id")?{id:flag("id")}:{query:flag("query","Fennec"),query_type:"internal"}});if(result.isError)throw Error("Notion tool reported a read error");return result;
}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else output(await main()); } catch (error: any) { console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; }
