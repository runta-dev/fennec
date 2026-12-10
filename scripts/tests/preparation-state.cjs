const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
const source=fs.readFileSync('native/macos/UI/panel.js','utf8');
const start=source.indexOf('window.renderPreparation =');
const end=source.indexOf('\n};',start)+3;
function element(tag){return {tag,children:[],attrs:{},classes:new Set(),classList:{add(name){this.owner.classes.add(name);}},append(...nodes){this.children.push(...nodes);},replaceChildren(){this.children=[];},setAttribute(k,v){this.attrs[k]=v;}};}
function node(tag){const el=element(tag);el.classList.owner=el;return el;}
const panel=node('panel'),messages=[];
const runtimePanel=node('runtime-panel');
const runtimeMessage=node('runtime-message');
const context=vm.createContext({window:{},authorized:true,visibleSessionCount:0,sessionListConnecting:true,routeResults:new Map(),document:{querySelector:selector=>selector==='#runtime-panel'?runtimePanel:selector==='#runtime-message'?runtimeMessage:panel,createElement:node},send:x=>messages.push(x),lastBillingPayload:{}});
vm.runInContext(source.slice(start,end),context);
for(const stage of ['installing_codex','connecting','configuring_routes']){
 context.window.renderPreparation({stage});
 assert.equal(panel.attrs['aria-busy'],'true');
 assert.ok(panel.children[0].children[1].classes.has('working'));
 assert.equal(panel.children.filter(x=>x.tag==='button').length,0);
}
for(const stage of ['failed']){
 runtimeMessage.className='runtime-note';
 runtimeMessage.hidden=false;
 runtimeMessage.children.push(node('span'));
 context.window.renderPreparation({stage});
 assert.equal(panel.attrs['aria-busy'],'false');
 assert.equal(runtimePanel.hidden,true,'failed setup with zero sessions must not stack an empty session card');
 assert.equal(runtimeMessage.hidden,true,'preparation banner suppresses duplicate session refresh error notes');
 assert.ok(!panel.children[0].children[1].classes.has('working'));
 const button=panel.children.find(x=>x.tag==='button');assert.ok(button);button.onclick();
 assert.equal(messages.pop(),stage==='credentials_required'?'login':'retry-runtime');
}
context.window.renderPreparation({stage:'offline',status:'network_offline'});
assert.equal(panel.hidden,false);
assert.equal(panel.attrs['aria-busy'],'false');
assert.equal(runtimePanel.hidden,true,'offline state with zero sessions must not show duplicate session card');
assert.equal(panel.children.filter(x=>x.tag==='button').length,0,'offline state recovers automatically without manual retry');
assert.equal(panel.children.filter(x=>x.tag==='p').length,1,'offline state explains automatic reconnection');
console.log('PASS preparation waits expose action; active work retains spinner');
for (const [status,title] of [['server_unreachable','[[i18n:ui.cant_reach_your_server]]'],['cloud_unreachable','[[i18n:ui.cant_reach_cloud_computer]]']]) {
 context.window.renderPreparation({stage:'unreachable',status});
 assert.equal(panel.hidden,false,'an unreachable computer is shown, not hidden as ready');
 assert.equal(panel.attrs['aria-busy'],'false','unreachable is a wait, not progress');
 assert.equal(panel.children[0].children[0].textContent,title);
 assert.ok(!panel.children[0].children[1].classes.has('working'),'no spinner while unreachable');
 assert.equal(panel.children.filter(x=>x.tag==='button').length,0,'reconnection is automatic');
 const detail=panel.children.filter(x=>x.tag==='p');
 assert.equal(detail.length,1);assert.equal(detail[0].textContent,'[[i18n:ui.reconnects_automatically]]');
}
console.log('PASS an unreachable computer reads like offline: named, no spinner, automatic reconnection');

context.window.renderPreparation({stage:'setup_retrying',status:'runtime_preparation_failed'});
assert.equal(panel.hidden,false);
assert.equal(panel.children[0].children[0].textContent,'[[i18n:ui.retrying_setup]]');
assert.equal(panel.children.filter(x=>x.tag==='button').length,0);
context.window.renderPreparation({stage:'session_unavailable',status:'session_unavailable'});
assert.equal(panel.children[0].children[0].textContent,'[[i18n:ui.sessions_connection_unavailable]]');
assert.equal(panel.attrs['aria-busy'],'false');
for (const stage of ['unreachable','offline','setup_retrying','session_unavailable']) {
 context.window.renderPreparation({stage});
 context.window.renderPreparation({stage:'agents_installed'});
 assert.equal(panel.hidden,true,'recovery clears the previous banner');
 assert.equal(panel.children.length,0,'recovery removes stale error contents');
 context.window.renderPreparation({stage:'agents_installed'});
 assert.equal(panel.hidden,true,'reapplying state after tab changes cannot restore an error');
}

for (const stage of ['waiting_credentials','credentials_required']) { context.window.renderPreparation({stage}); assert.equal(panel.hidden,true); assert.equal(panel.children.length,0); }

for(const status of ['native_credentials_need_attention','model_routes_need_attention']){
 context.routeResults.clear();
 context.window.renderPreparation({stage:'agents_installed',status});
 assert.equal(panel.hidden,true,'agent results arriving later must not leave a global credential error');
 assert.equal(panel.children.length,0,'no ineffective global retry for an agent sign-in');
}

context.routeResults.set('claude',{status:'configured'});
context.routeResults.set('opencode',{status:'installation_failed'});
context.window.renderPreparation({stage:'agents_installed',status:'model_routes_need_attention'});
assert.equal(panel.hidden,true,'one failed agent must not show a global setup blocker');
context.window.renderPreparation({stage:'connecting'});
assert.equal(runtimePanel.hidden,true,'connecting must not show an empty session card');
context.visibleSessionCount=2;
context.window.renderPreparation({stage:'connecting'});
assert.equal(runtimePanel.hidden,false,'existing sessions remain visible while connecting');
context.visibleSessionCount=0;
context.window.renderPreparation({stage:'agents_installed'});
assert.equal(runtimePanel.hidden,false,'completed preparation may show the empty state');

context.window.renderPreparation({stage:'connecting'});
context.window.renderPreparation({stage:'disabled'});
assert.equal(panel.hidden,false);
assert.equal(runtimePanel.hidden,true,'intentional cloud deletion must not expose stale sessions');
assert.equal(panel.attrs['aria-busy'],'false','deleted cloud is not still preparing');
assert.equal(panel.children.length,1);
assert.equal(panel.children.filter(x=>x.tag==='button').length,0,'disabled cloud does not expose deletion/management UI');
console.log('PASS disabled cloud state renders cleanly without failure, loading, or deletion UI');

for (const stage of ['installing_session_service', 'installing_magpie', 'configuring_routes']) {
 context.window.renderPreparation({stage, session_service_ready:'true'});
 assert.equal(panel.hidden,true,'a ready session service must not wait for background configuration');
 assert.equal(runtimePanel.hidden,false,'a ready empty list remains available');
 assert.equal(context.sessionListConnecting,false);
 assert.equal(panel.children.length,0);
}
context.window.renderPreparation({stage:'connecting',session_service_ready:'false'});
assert.equal(panel.hidden,false,'a lost connection must restore preparation');
assert.equal(context.sessionListConnecting,true);

let plansOpened=0;
context.window.openPlans=()=>{plansOpened++;};
context.lastBillingPayload={};
context.window.renderPreparation({stage:'unreachable',status:'billing_restricted'});
assert.equal(panel.hidden,false);
assert.equal(panel.children[0].children[0].textContent,'[[i18n:ui.choose_plan_or_add_credits_to_create_cloud_computer]]');
assert.equal(panel.children.filter(x=>x.tag==='p').length,0,'billing-restricted unreachable does not say reconnects automatically');
const billingButtons=panel.children.filter(x=>x.tag==='button');
assert.equal(billingButtons.length,2,'billing-restricted unreachable exposes plan action and retry');
assert.equal(billingButtons[0].textContent,'[[i18n:ui.choose_a_plan]]');
billingButtons[0].onclick();
assert.equal(plansOpened,0,'Choose a plan opens the Runta dashboard instead of the in-app plan view');
assert.equal(messages.pop(),'open-plans','Choose a plan opens <dashboard>/usage?view=plans via native handler');
billingButtons[1].onclick();
assert.equal(messages.pop(),'retry-runtime','Retry stays wired to retry-runtime');
context.lastBillingPayload={plan:'starter'};
context.window.renderPreparation({stage:'unreachable',status:'billing_restricted'});
const topUpButtons=panel.children.filter(x=>x.tag==='button');
assert.equal(topUpButtons[0].textContent,'[[i18n:ui.add_credits]]');
topUpButtons[0].onclick();
assert.equal(plansOpened,0,'Add credits does not open in-app plan view');
assert.equal(messages.pop(),'open-billing','active-plan user opens <dashboard>/billing for credit top-up');
const swift=fs.readFileSync('native/macos/Fennec.swift','utf8');
assert.ok(swift.includes('case "open-plans":')&&swift.includes('appendingPathComponent("usage")')&&swift.includes('URLQueryItem(name: "view", value: "plans")'),'Fennec.swift open-plans opens <dashboard>/usage?view=plans');
console.log('PASS billing-restricted unreachable opens Runta dashboard plans/billing in browser');

// Ask 1, 2, 3: calm cloud setup stage labels, reassurance line, and complete translations.
{
 const catalog=JSON.parse(fs.readFileSync('native/macos/UI/translations.json','utf8')).messages;
 const locales=[...new Set(Object.values(catalog).flatMap(row=>Object.keys(row)))].sort();
 const alarming=/\b(migrat\w*|credentials?|sync\w*|restor\w*|accounts?|gateway)\b/i;
 const fullStops=['.',String.fromCharCode(0x3002),String.fromCharCode(0xff0e)];
 const validateEntry=entry=>{
  for(const locale of locales){
   const text=(entry?.[locale]||'').trim();
   if(!text)return `missing ${locale}`;
   if(fullStops.some(s=>text.endsWith(s)))return `trailing period in ${locale}`;
  }
  return null;
 };
 const stages=['allocating','checking_resources','installing_session_service','installing_magpie','starting_magpie','migrating_credentials','restoring_model_accounts','configuring_routes','installing_model_plugins','discovering_providers','detecting_versions','syncing_versions','runtime_ready'];
 const checkedKeys=new Set(['ui.reading_sign_in_credentials','ui.waiting_for_model_gateway_configuration','ui.cloud_setup_no_sign_ins_copied']);
 for(const stage of stages){
  context.window.renderPreparation({stage});
  const token=panel.children[0].children[0].textContent;
  const key=token.match(/^\[\[i18n:(.+)\]\]$/)?.[1];
  assert.ok(key,`stage ${stage} uses an i18n token`);
  checkedKeys.add(key);
  const en=catalog[key]?.['en-US']||'';
  assert.ok(en&&!alarming.test(en),`stage ${stage} label must be calm, got ${JSON.stringify(en)}`);
  const notes=panel.children.filter(x=>x.tag==='p');
  assert.equal(notes.length,1,`active stage ${stage} shows one reassurance line`);
  assert.equal(notes[0].textContent,'[[i18n:ui.cloud_setup_no_sign_ins_copied]]');
 }
 // Ask 1 key failure: alarming copy is rejected and configuring_routes stays separate from per-agent config.
 assert.equal(alarming.test('Migrating model credentials'),true);
 context.window.renderPreparation({stage:'configuring_routes'});
 assert.equal(panel.children[0].children[0].textContent,'[[i18n:ui.finishing_cloud_computer_setup]]');
 // Ask 2 key failure: failed/offline preparation does not render the active-setup reassurance line.
 context.window.renderPreparation({stage:'failed'});
 assert.ok(!panel.children.some(x=>x.tag==='p'&&x.textContent==='[[i18n:ui.cloud_setup_no_sign_ins_copied]]'));
 // Ask 3 happy path + key failure: every touched key covers all locales without trailing periods.
 for(const key of checkedKeys)assert.equal(validateEntry(catalog[key]),null,key);
 assert.match(validateEntry({'en-US':'No agent sign-ins are copied until you choose'}),/^missing /);
 assert.match(validateEntry({...catalog['ui.cloud_setup_no_sign_ins_copied'],'en-US':'No agent sign-ins are copied until you choose.'}),/trailing period/);
 console.log('PASS calm cloud setup copy, reassurance line, and translations');
}
