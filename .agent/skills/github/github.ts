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

const SERVICE="github";

async function main(){
  let token=process.env.GITHUB_TOKEN||process.env.GH_TOKEN||"";
  if(!token){try{const hosts=await text(process.env.GH_HOSTS_FILE||join(home,".config/gh/hosts.yml"));const section=hosts.match(/(?:^|\n)github\.com:\n([\s\S]*?)(?=\n[^\s]|$)/)?.[1]||"";token=section.match(/\boauth_token:\s*["']?([^\s"']+)/)?.[1]||"";}catch{}}
  required(token,"GITHUB_TOKEN, GH_TOKEN or github.com oauth_token in gh hosts.yml");
  const headers=jsonHeaders(token,{Accept:"application/vnd.github+json","X-GitHub-Api-Version":"2022-11-28"});
  const repo=flag("repo");if(repo&&!/^[\w.-]+\/[\w.-]+$/.test(repo))throw Error("Invalid --repo owner/name");
  let route=flag("path",repo?"/repos/"+repo+"/issues?state=all&per_page="+Number(flag("limit","10")):"/user");
  if(!route.startsWith("/")||route.startsWith("//"))throw Error("--path must be a GitHub API path");
  if(action==="read"||action==="status")return request("https://api.github.com"+route,{headers});
  if(action==="write"){confirm();return request("https://api.github.com"+route,{method:flag("method","POST"),headers,body:JSON.stringify(await body())});}
  throw Error("Commands: read [--repo OWNER/REPO | --path /PATH], write --path /PATH --body FILE --confirm");
}

try { if (has("help")) console.log("Read SKILL.md for commands, credentials and write authorization. Default: read; --summary redacts returned content."); else output(await main()); } catch (error: any) { console.error(JSON.stringify({ok:false,service:SERVICE,error:error.message || "Operation failed"})); process.exitCode=1; }
