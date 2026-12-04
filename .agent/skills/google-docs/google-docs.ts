import { readFile, writeFile, rename, mkdir } from "node:fs/promises";
import { createDecipheriv } from "node:crypto";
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
  for (let attempt = 0; attempt < 4; attempt++) {
  const response = await fetch(url, {...init, redirect:"error", signal:AbortSignal.timeout(45000)});
  const raw = await response.text();
  let result: any;
  try { result = raw ? JSON.parse(raw) : {ok:true}; } catch { throw Error("Service returned a non-JSON response"); }
  const limited = response.status === 429 || result.error?.errors?.some((error: any) => ["rateLimitExceeded", "userRateLimitExceeded"].includes(error.reason));
  if (limited && (!init.method || init.method === "GET") && attempt < 3) { await Bun.sleep(1000 * 2 ** attempt); continue; }
  if (limited) throw Error("Google read quota is temporarily exhausted; retry later (no sign-in required)");
  if (!response.ok) throw Error("Service returned HTTP " + response.status + (response.status === 401 || response.status === 403 ? "; verify authentication and resource permissions" : ""));
  return result;
  }
}
function summarize(value: any): any {
  if (Array.isArray(value)) return {items:value.length};
  if (value && typeof value === "object") { const result:any={fields:Object.keys(value)}; for (const [key,item] of Object.entries(value)) { if (Array.isArray(item)) result[key]={items:item.length}; else if (["authenticated","count","total","rows","has_more","tool_count","character_count","status","dataset","environment"].includes(key)) result[key]=item; } return result; }
  return {type:typeof value};
}
function output(value:any) { console.log(JSON.stringify(has("summary") ? {ok:true,service:SERVICE,operation:action,summary:summarize(value)} : value, null,2)); }
const jsonHeaders = (token:string, extra:Record<string,string>={}) => ({Authorization:"Bearer "+token,"Content-Type":"application/json",...extra});

const SERVICE="google-docs";

async function main(){
 let token=process.env.GOOGLE_ACCESS_TOKEN||"";let cfg:any={};let path=process.env.GOOGLE_TOKEN_FILE||join(home,".fen/google-docs/token.json");let rcloneRaw="",rcloneBlock="",rclonePath=process.env.RCLONE_CONFIG||join(home,".config/rclone/rclone.conf");
 if(!token){cfg=await config(path);if(!cfg.access_token){try{rcloneRaw=await text(rclonePath);const section=process.env.RCLONE_REMOTE||"gdrive";const block=rcloneRaw.split("["+section+"]")[1]?.split(/\n\[/)[0]||"";rcloneBlock=block;cfg=JSON.parse(block.match(/^token\s*=\s*(.+)$/m)?.[1]||"{}");}catch{throw Error("Cannot read Google OAuth token");}}token=cfg.access_token;}
 const expiry=cfg.expiry||cfg.expires_at;
 if(!process.env.GOOGLE_ACCESS_TOKEN&&expiry&&Date.parse(expiry)<Date.now()+60000){const client=await config(process.env.GOOGLE_CLIENT_FILE||join(home,".fen/google-docs/client_secret.json"));const credentials=client.installed||client.web||client;if(rcloneRaw){const customID=rcloneBlock.match(/^client_id\s*=\s*(.+)$/m)?.[1]?.trim();const customSecret=rcloneBlock.match(/^client_secret\s*=\s*(.+)$/m)?.[1]?.trim();if(!credentials.client_id)credentials.client_id=customID||"202264815644.apps.googleusercontent.com";if(!credentials.client_secret){const encrypted=customSecret||(!customID?"eX8GpZTVx3vxMWVkuuBdDWmAUE6rGhTwVrvG9GhllYccSdj2-mvHVg":"");if(encrypted){const bytes=Buffer.from(encrypted,"base64url");const cipher=createDecipheriv("aes-256-ctr",Buffer.from("9c935b48730a554d6bfd7c63c886a92bd390198eb8128afbf4de162b8b95f638","hex"),bytes.subarray(0,16));credentials.client_secret=Buffer.concat([cipher.update(bytes.subarray(16)),cipher.final()]).toString();}}}const fresh=await request("https://oauth2.googleapis.com/token",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",refresh_token:required(cfg.refresh_token,"Google refresh token"),client_id:required(process.env.GOOGLE_CLIENT_ID||credentials.client_id,"GOOGLE_CLIENT_ID matching this OAuth grant"),client_secret:required(process.env.GOOGLE_CLIENT_SECRET||credentials.client_secret,"GOOGLE_CLIENT_SECRET")})});token=fresh.access_token;cfg={...cfg,access_token:token,expiry:new Date(Date.now()+fresh.expires_in*1000).toISOString()};if(rcloneRaw){const section=process.env.RCLONE_REMOTE||"gdrive";const parts=rcloneRaw.split("["+section+"]");const block=parts[1];parts[1]=block.replace(/^token\s*=\s*.+$/m,"token = "+JSON.stringify(cfg));await atomic(rclonePath,parts.join("["+section+"]"));}else await atomic(path,JSON.stringify(cfg,null,2));}
 required(token,"GOOGLE_ACCESS_TOKEN or Google OAuth token file / rclone config");const headers=jsonHeaders(token);
 if(action==="monitor") {
   const path=flag("state",process.env.FENNEC_TRIGGER_STATE?join(process.env.FENNEC_TRIGGER_STATE,"google-health.json"):join(home,".fen/google-docs/health_state.json"));const state=await config(path);
   try {const result=await request("https://www.googleapis.com/drive/v3/about?fields=user(emailAddress)",{headers});Object.assign(state,{transient_streak:0,last_error:"",last_ok:Date.now()/1000,email:result.user?.emailAddress});if(!has("shadow"))await atomic(path,JSON.stringify(state));return {authenticated:!!result.user?.emailAddress,drive_available:true};}
   catch(error:any){if(!/quota|rateLimit|HTTP 429|HTTP 5\d\d/.test(error.message))throw error;const verified=await request("https://oauth2.googleapis.com/tokeninfo?access_token="+encodeURIComponent(token));state.transient_streak=(state.transient_streak||0)+1;state.last_check=Date.now()/1000;state.last_error="Drive quota temporarily unavailable";if(!has("shadow"))await atomic(path,JSON.stringify(state));if(state.transient_streak>=3)throw Error("Drive quota unavailable for three consecutive checks; token remains valid");return {authenticated:Number(verified.expires_in)>0,drive_available:false,transient_streak:state.transient_streak};}
 }
 if(action==="read"||action==="status"){if(flag("id"))return request("https://docs.googleapis.com/v1/documents/"+encodeURIComponent(flag("id")),{headers});return request("https://www.googleapis.com/drive/v3/files?pageSize=10&fields=files(id,name,mimeType),nextPageToken&q="+encodeURIComponent("trashed = false and mimeType = 'application/vnd.google-apps.document'"),{headers});}
 if(action==="create"){confirm();return request("https://docs.googleapis.com/v1/documents",{method:"POST",headers,body:JSON.stringify(await body())});}
 if(action==="write"){confirm();return request("https://docs.googleapis.com/v1/documents/"+encodeURIComponent(required(flag("id"),"--id"))+":batchUpdate",{method:"POST",headers,body:JSON.stringify(await body())});}
 throw Error("Commands: read [--id DOCUMENT], create --body FILE --confirm, write --id DOCUMENT --body FILE --confirm");
}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else output(await main()); } catch (error: any) { if(action==="monitor"&&!has("shadow")&&String(error.message).includes("HTTP 401")){console.log(JSON.stringify({fire:"Google Drive authorization expired",key:"google-docs-reauth-"+new Date().toISOString().slice(0,10),link:"https://accounts.google.com/",detail:"Restore the existing account session through the supported sign-in flow."}));}else {console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; } }
