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
 let token=process.env.GOOGLE_ACCESS_TOKEN||"";let cfg:any={};let path=process.env.GOOGLE_TOKEN_FILE||join(home,".fen/google-docs/token.json");let rcloneRaw="",rclonePath=process.env.RCLONE_CONFIG||join(home,".config/rclone/rclone.conf");
 if(!token){cfg=await config(path);if(!cfg.access_token){try{rcloneRaw=await text(rclonePath);const section=process.env.RCLONE_REMOTE||"gdrive";const block=rcloneRaw.split("["+section+"]")[1]?.split(/\n\[/)[0]||"";cfg=JSON.parse(block.match(/^token\s*=\s*(.+)$/m)?.[1]||"{}");}catch{throw Error("Cannot read Google OAuth token");}}token=cfg.access_token;}
 const expiry=cfg.expiry||cfg.expires_at;
 if(!process.env.GOOGLE_ACCESS_TOKEN&&expiry&&Date.parse(expiry)<Date.now()+60000){const client=await config(process.env.GOOGLE_CLIENT_FILE||join(home,".fen/google-docs/client_secret.json"));const credentials=client.installed||client.web||client;const fresh=await request("https://oauth2.googleapis.com/token",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",refresh_token:required(cfg.refresh_token,"Google refresh token"),client_id:required(process.env.GOOGLE_CLIENT_ID||credentials.client_id,"GOOGLE_CLIENT_ID matching this OAuth grant"),client_secret:required(process.env.GOOGLE_CLIENT_SECRET||credentials.client_secret,"GOOGLE_CLIENT_SECRET")})});token=fresh.access_token;cfg={...cfg,access_token:token,expiry:new Date(Date.now()+fresh.expires_in*1000).toISOString()};if(rcloneRaw){const section=process.env.RCLONE_REMOTE||"gdrive";const parts=rcloneRaw.split("["+section+"]");const block=parts[1];parts[1]=block.replace(/^token\s*=\s*.+$/m,"token = "+JSON.stringify(cfg));await atomic(rclonePath,parts.join("["+section+"]"));}else await atomic(path,JSON.stringify(cfg,null,2));}
 required(token,"GOOGLE_ACCESS_TOKEN or Google OAuth token file / rclone config");const headers=jsonHeaders(token);
 if(action==="read"||action==="status"){if(flag("id"))return request("https://docs.googleapis.com/v1/documents/"+encodeURIComponent(flag("id")),{headers});return request("https://www.googleapis.com/drive/v3/files?pageSize=10&fields=files(id,name,mimeType),nextPageToken&q="+encodeURIComponent("trashed = false and mimeType = 'application/vnd.google-apps.document'"),{headers});}
 if(action==="create"){confirm();return request("https://docs.googleapis.com/v1/documents",{method:"POST",headers,body:JSON.stringify(await body())});}
 if(action==="write"){confirm();return request("https://docs.googleapis.com/v1/documents/"+encodeURIComponent(required(flag("id"),"--id"))+":batchUpdate",{method:"POST",headers,body:JSON.stringify(await body())});}
 throw Error("Commands: read [--id DOCUMENT], create --body FILE --confirm, write --id DOCUMENT --body FILE --confirm");
}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else output(await main()); } catch (error: any) { console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; }
