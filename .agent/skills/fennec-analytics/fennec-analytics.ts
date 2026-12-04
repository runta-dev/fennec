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

const SERVICE="fennec-analytics";

async function main(){
 const cfg=await config(process.env.FENNEC_ANALYTICS_CONFIG||join(home,".fen/analytics/config.json"));const account=required(process.env.CLOUDFLARE_ACCOUNT_ID||cfg.account_id,"CLOUDFLARE_ACCOUNT_ID or config account_id");let token=process.env.CLOUDFLARE_API_TOKEN||cfg.api_token;
 if(!token){const path=process.env.WRANGLER_CONFIG||cfg.wrangler_config||join(home,".config/.wrangler/config/default.toml");let raw=await text(path);const read=(key:string)=>raw.match(new RegExp("^"+key+"\\s*=\\s*\"([^\"]*)\"","m"))?.[1]||"";token=read("oauth_token");if(!token||Date.parse(read("expiration_time"))<Date.now()+120000){const fresh=await request("https://dash.cloudflare.com/oauth2/token",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",client_id:"54d11594-84e4-41aa-b438-e81b8fa78ee7",refresh_token:required(read("refresh_token"),"Wrangler refresh_token")})});token=fresh.access_token;for(const [key,value] of Object.entries({oauth_token:token,refresh_token:fresh.refresh_token||read("refresh_token"),expiration_time:new Date(Date.now()+fresh.expires_in*1000).toISOString()})){const line=key+" = "+JSON.stringify(value);raw=new RegExp("^"+key+"\\s*=.*$","m").test(raw)?raw.replace(new RegExp("^"+key+"\\s*=.*$","m"),line):raw+"\n"+line;}await atomic(path,raw);}}
 required(token,"Cloudflare API token or existing Wrangler OAuth");const env=flag("env","prod");if(!["prod","integration","test"].includes(env))throw Error("--env must be prod, integration or test");const dataset=env==="prod"?cfg.dataset||"fennec_telemetry":env==="integration"?cfg.integration_dataset||"fennec_telemetry_integration":cfg.test_dataset||"fennec_telemetry_test";if(!/^\w+$/.test(dataset))throw Error("Invalid dataset name");
 let sql="SELECT COUNT() AS rows, SUM(_sample_interval) AS events FROM "+dataset+" WHERE timestamp > NOW() - INTERVAL '1' DAY";
 if(action==="sql")sql=await text(required(flag("file"),"--file"));else if(!["read","status","monitor"].includes(action))throw Error("Commands: read [--env prod|integration|test], sql --file FILE. Analytics access is read-only.");
 if(!/^\s*(SELECT|WITH)\b/i.test(sql)||/;\s*\S/.test(sql)||/\b(INSERT|UPDATE|DELETE|DROP|ALTER|CREATE|TRUNCATE)\b/i.test(sql))throw Error("Only one read-only SQL statement is supported");
 return {environment:env,dataset,...await request("https://api.cloudflare.com/client/v4/accounts/"+encodeURIComponent(account)+"/analytics_engine/sql",{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"text/plain"},body:sql})};
}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else { const result=await main(); if(action==="monitor")console.log(JSON.stringify({ok:true,service:SERVICE,rows:result.rows,data_rows:result.data?.length||0})); else output(result); } } catch (error: any) { console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; }
