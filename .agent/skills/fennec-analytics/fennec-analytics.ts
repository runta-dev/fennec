import { launchWatch } from "./launch-watch";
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
 if(action==="sql")sql=await text(required(flag("file"),"--file"));else if(!["read","status","monitor","relay","launch-watch"].includes(action))throw Error("Commands: launch-watch --env prod [--state DIR | --report], read [--env prod|integration|test], sql --file FILE, relay [--days N] [--min-version V] [--include-internal]. Analytics access is read-only.");
 const query=async(sql:string)=>{
  if(!/^\s*(SELECT|WITH)\b/i.test(sql)||/;\s*\S/.test(sql)||/\b(INSERT|UPDATE|DELETE|DROP|ALTER|CREATE|TRUNCATE)\b/i.test(sql))throw Error("Only one read-only SQL statement is supported");
  return request("https://api.cloudflare.com/client/v4/accounts/"+encodeURIComponent(account)+"/analytics_engine/sql",{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"text/plain"},body:sql});
 };
 if(action==="launch-watch")return launchWatch(query,dataset,env,flag,has);
 if(action==="relay")return {environment:env,dataset,...await relayReport(query,dataset)};
 return {environment:env,dataset,...await query(sql)};
}

// relay: Mac Relay drops and recoveries per device and day (FEN-1111), from
// relay_disconnected / relay_reconnected (docs/telemetry.md). Days are UTC+8
// by receipt time. Only stable menu bar installs; known synthetic installs,
// accounts that ran dev menubar/cloud builds in the window, and installs those
// accounts signed in on are left out unless --include-internal. A device-day
// with activity but no relay events is 0 only when the install is known to
// send them (--min-version, or it sent one in the window); otherwise unknown.
// Devices are shown as an 8-character install prefix, never account IDs.
const RELAY_NOT_DROPS=["daemon_restart","unclean_restart","rotation"];
const SYNTHETIC_INSTALLS=["02a1325c","ef96cc36","deadbeef"];
function versionAtLeast(v:string,min:string){const a=v.split(/[.-]/).map(Number),b=min.split(/[.-]/).map(Number);for(let i=0;i<b.length;i++){const x=a[i]||0,y=b[i]||0;if(Number.isNaN(x))return false;if(x!==y)return x>y;}return true;}
async function relayReport(query:(sql:string)=>Promise<any>,dataset:string){
 const days=Math.min(Math.max(parseInt(flag("days","7"),10)||7,1),90);const minVersion=flag("min-version");
 if(minVersion&&!/^\d+(\.\d+)*$/.test(minVersion))throw Error("--min-version must look like 0.5.46");
 const window="timestamp > NOW() - INTERVAL '"+days+"' DAY";
 let exclude=SYNTHETIC_INSTALLS.map(p=>"blob7 NOT LIKE '"+p+"%'").join(" AND ");
 let internal=0;
 if(!has("include-internal")){
  const accounts=(await query("SELECT blob16 AS u FROM "+dataset+" WHERE "+window+" AND blob4 = 'dev' AND blob2 IN ('menubar','cloud') AND blob16 != '' GROUP BY u")).data||[];
  const ids=accounts.map((r:any)=>r.u).filter((u:string)=>/^[0-9a-f-]{36}$/.test(u));internal=ids.length;
  if(ids.length){const list=ids.map((u:string)=>"'"+u+"'").join(",");
   const linked=((await query("SELECT blob7 AS i FROM "+dataset+" WHERE "+window+" AND blob16 IN ("+list+") GROUP BY i")).data||[]).map((r:any)=>r.i).filter((i:string)=>/^[0-9a-f-]{36}$/.test(i));
   exclude+=" AND blob16 NOT IN ("+list+")"+(linked.length?" AND blob7 NOT IN ("+linked.map((i:string)=>"'"+i+"'").join(",")+")":"");}
 }
 const where=window+" AND blob2 = 'menubar' AND blob4 = 'stable' AND "+exclude;
 const day="formatDateTime(toStartOfDay(timestamp + INTERVAL '8' HOUR), '%Y-%m-%d')";
 const activity=(await query("SELECT "+day+" AS day, blob7 AS install, blob3 AS version, SUM(_sample_interval) AS events FROM "+dataset+" WHERE "+where+" GROUP BY day, install, version")).data||[];
 const relay=(await query("SELECT "+day+" AS day, blob7 AS install, blob1 AS event, blob12 AS reason, SUM(_sample_interval * double5) AS count, SUM(_sample_interval * double2) AS duration_ms, max(double2 * IF(double5 = 1, 1, 0)) AS max_ms FROM "+dataset+" WHERE "+where+" AND blob1 IN ('relay_disconnected','relay_reconnected') GROUP BY day, install, event, reason")).data||[];
 const sends=new Set(relay.map((r:any)=>r.install));const rows=new Map<string,any>();
 const row=(d:string,i:string)=>{const k=d+"|"+i;if(!rows.has(k))rows.set(k,{day:d,device:i.slice(0,8),versions:[],drops:0,restarts:0,rotations:0,reasons:{},recovered:0,recovery_ms_total:0,recovery_max_ms:0,instrumented:false,_i:i});return rows.get(k);};
 for(const a of activity){const r=row(a.day,a.install);if(!r.versions.includes(a.version))r.versions.push(a.version);if(sends.has(a.install)||(minVersion&&versionAtLeast(a.version,minVersion)))r.instrumented=true;}
 for(const e of relay){const r=row(e.day,e.install);r.instrumented=true;const n=Number(e.count),ms=Number(e.duration_ms),real=!RELAY_NOT_DROPS.includes(e.reason);
  if(e.event==="relay_disconnected"){if(real){r.drops+=n;r.reasons[e.reason]=(r.reasons[e.reason]||0)+n;}else if(e.reason==="rotation")r.rotations+=n;else r.restarts+=n;}
  else if(real){r.recovered+=n;r.recovery_ms_total+=ms;r.recovery_max_ms=Math.max(r.recovery_max_ms,Number(e.max_ms));}}
 const out=[...rows.values()].sort((a,b)=>a.day.localeCompare(b.day)||a.device.localeCompare(b.device)).map(r=>{const{_i,recovery_ms_total,...rest}=r;return r.instrumented?{...rest,recovery_mean_ms:r.recovered?Math.round(recovery_ms_total/r.recovered):null}:{day:r.day,device:r.device,versions:r.versions,drops:"unknown",restarts:"unknown",note:"no relay events from this install in the window and its version is not known to send them"};});
 return {days,timezone:"UTC+8 (receipt time)",filters:{channel:"stable",client:"menubar",synthetic_installs_excluded:SYNTHETIC_INSTALLS.length,internal_accounts_excluded:internal,min_version:minVersion||null},not_drops:RELAY_NOT_DROPS,rows:out};
}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else { const result=await main(); if(action==="monitor")console.log(JSON.stringify({ok:true,service:SERVICE,rows:result.rows,data_rows:result.data?.length||0})); else if(result !== null) output(result); } } catch (error: any) { console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; }
