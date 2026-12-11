const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
const source=fs.readFileSync('native/macos/UI/panel.js','utf8');
const html=fs.readFileSync('native/macos/UI/index.html','utf8');
assert.equal((html.match(/class="[^"]*\blogin\b[^"]*"/g)||[]).length,1,'one login entry only');
assert.match(html, /<div id="app-footer" class="app-footer" hidden>/, 'hide the iOS link before auth resolves');
const elements=new Map();
function element(key){if(!elements.has(key))elements.set(key,{hidden:false,disabled:false,textContent:'',attributes:{},classList:{add(){},remove(){},toggle(){}},setAttribute(name,value){this.attributes[name]=value},removeAttribute(name){delete this.attributes[name]},replaceChildren(...children){this.children=children}});return elements.get(key);}
const actions=[];
const context=vm.createContext({window:{renderAgents(){},renderBilling(){}},authorized:false,selfHosted:false,sessionListConnecting:true,visibleSessionCount:0,detectedAgents:[],routeResults:new Map(),takeoverAgents:new Set(),activeTakeoverAgents:new Set(),takeoverChanging:false,gatewayModels:[],localGatewayModels:new Map(),localGatewayPending:new Set(),nativeModelStates:new Map(),nativeAccountStates:new Map(),nativeAccountPending:new Set(),nativeModelRequests:new Map(),modelSaving:false,userMenu:{hidden:false},tab:x=>actions.push('tab:'+x),send:x=>actions.push(x),document:{createElement:()=>({textContent:"",style:{},classList:{toggle(){}}}),querySelector:element,querySelectorAll:selector=>selector==='.login'?[element('.header-login')]:selector.split(',').map(part=>element(part.trim()))}});
context.expandedProviders=new Set();
context.disabledAgents=new Set(['claude']);
context.cloudEnableConfirmedAgents=new Set(['codex']);
context.clearTimeout=clearTimeout;
context.translate=value=>value;
let providerRenders=0;
context.window.renderProviders=()=>{providerRenders++};
vm.runInContext(fs.readFileSync('native/macos/UI/providers.js','utf8'),context);
vm.runInContext("providerManagement={providers:[{id:'codex'}]}; providerEditors.set('codex',{}); expandedProviders.add('codex'); const pendingFlow={stopped:false}; providerFlows.add(pendingFlow);",context);
{
 const start=source.indexOf('function renderAccountMenu()');const end=source.indexOf('\n}',start)+2;
 vm.runInContext(source.slice(start,end),context);
}
for(const name of ['renderLogin','renderAuthorized','renderIOSDownload','renderProfile','renderSignedOut']){
 const start=source.indexOf('window.'+name+' =');const end=source.indexOf('\n};',start)+3;
 vm.runInContext(source.slice(start,end),context);
}
context.window.renderLogin('',false);
assert.equal(element('#notice').hidden,true);
context.window.renderLogin('Connecting',true);
assert.equal(element('#notice').hidden,false);
// Multi-line admission notices keep their line breaks (FEN-905).
assert.equal(element('#notice').children[0].style.whiteSpace,'pre-line');
assert.equal(element('.header-login').disabled,true);
assert.deepEqual(actions,[],'login feedback must not switch tabs');
context.window.renderAuthorized();
assert.equal(providerRenders,1,'sign-in renders the provider loading state');
assert.equal(vm.runInContext('providerManagementLoading',context),true,'sign-in preloads the provider catalog');
assert.equal(element('.header-login').attributes['data-i18n'],'ui.account');
context.window.renderProfile('[[i18n:ui.account]]');
assert.equal(element('.header-login').textContent,'[[i18n:ui.account]]');
assert.equal(element('.header-login').attributes['data-i18n'],undefined,'user identity is not a message key');
assert.equal(element('#session-signin').hidden,true);
assert.equal(element('.header-login').disabled,false);
context.window.renderSignedOut();
assert.equal(context.disabledAgents.size,0,'sign-out forgets the disabled agents of the previous account');
assert.equal(context.cloudEnableConfirmedAgents.size,0,'sign-out forgets the cloud confirmations of the previous account');
assert.equal(vm.runInContext('providerManagement',context),null,'sign out clears the provider catalog');
assert.equal(vm.runInContext('providerEditors.size',context),0,'sign out clears account editors');
assert.equal(vm.runInContext('pendingFlow.stopped',context),true,'sign out stops provider sign-in polling');
assert.equal(context.expandedProviders.size,0,'sign out clears expanded provider rows');
assert.equal(element('#app-footer').hidden,true,'sign out hides the iOS link again');
assert.equal(element('#session-signin').hidden,false);
assert.equal(element('#runtime-panel').hidden,true);
assert.equal(element('.header-login').disabled,false);
console.log('PASS single login entry, normal first-launch state and logout transitions');

// A paired self-hosted computer is signed in without a Runta account: the header
// names the server, the menu unpairs, and iPhone pairing (Runta only) is hidden.
context.window.renderAuthorized(true);
context.window.renderIOSDownload(false);
assert.equal(element('.header-login').attributes['data-i18n'],'ui.your_server');
assert.equal(element('#logout span').attributes['data-i18n'],'ui.unpair_server');
assert.equal(element('#account-sign-out span').attributes['data-i18n'],'ui.unpair_server');
assert.equal(element('.header-login').attributes['data-i18n'],'ui.your_server','the account menu label must not touch the header');
assert.equal(element('#app-footer').hidden,true);
assert.equal(element('#session-signin').hidden,true);
context.window.renderProfile('someone@example.com');
assert.equal(element('.header-login').attributes['data-i18n'],'ui.your_server','a Runta profile must not replace the server label');
context.window.renderSignedOut();
assert.equal(element('#logout span').attributes['data-i18n'],'ui.sign_out');
assert.equal(element('#app-footer').hidden,true);
context.window.renderAuthorized();
assert.equal(element('.header-login').attributes['data-i18n'],'ui.account');
context.window.renderProfile('someone@example.com');
assert.equal(element('#app-footer').hidden,true,'wait for the current account’s Fennec usage state');
context.window.renderIOSDownload(false);
assert.equal(element('#app-footer').hidden,false);
context.window.renderIOSDownload(true);
assert.equal(element('#app-footer').hidden,true,'hide for an account that used iOS');
context.window.renderIOSDownload(false);
context.window.renderIOSDownload();
assert.equal(element('#app-footer').hidden,true,'an account change clears the prior state');
context.window.renderSignedOut();
context.window.renderIOSDownload(false);
assert.equal(element('#app-footer').hidden,true,'usage data cannot show the footer after sign-out');
console.log('PASS self-hosted principal header, unpair menu and Runta-only entries');

// Background rerenders must preserve the in-flight native login control state.
const loginActions=[];
let loginButtons=[];
const nativeLogin=vm.createContext({window:{},send:action=>loginActions.push(action),document:{querySelectorAll:()=>loginButtons}});
vm.runInContext(fs.readFileSync('native/macos/UI/agent-login.js','utf8'),nativeLogin);
const loginButton=()=>({dataset:{agent:'claude'},disabled:false,attributes:{},setAttribute(k,v){this.attributes[k]=v},removeAttribute(k){delete this.attributes[k]}});
let button=loginButton();loginButtons=[button];
nativeLogin.window.configureAgentLoginControl(button,true);
nativeLogin.window.startAgentLogin('claude');
assert.equal(button.disabled,true);
assert.equal(button.attributes['aria-busy'],'true');
button=loginButton();loginButtons=[button];
nativeLogin.window.configureAgentLoginControl(button,true);
assert.equal(button.disabled,true,'rerender must retain pending state');
nativeLogin.window.startAgentLogin('claude');
assert.equal(loginActions.length,1,'pending login must not dispatch twice');
nativeLogin.window.renderAgentLoginStarted(null,'claude');
assert.equal(button.disabled,false,'failed opening must allow another attempt');
assert.equal(button.attributes['aria-busy'],undefined);
nativeLogin.window.startAgentLogin('claude');
nativeLogin.window.configureAgentLoginControl(button,false);
nativeLogin.window.renderAgentLoginStarted({},'claude');
assert.equal(button.disabled,true,'completion must not enable an unavailable route');
nativeLogin.window.configureAgentLoginControl(button,true);
nativeLogin.window.startAgentLogin('claude');
nativeLogin.window.resetAgentLogin();
assert.equal(button.disabled,false);
assert.equal(button.attributes['aria-busy'],undefined);
console.log('PASS native login pending state across rerender, failure, route loss, and reset');
