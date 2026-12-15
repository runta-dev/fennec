const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');

const source = fs.readFileSync('native/macos/UI/panel.js', 'utf8');
const expression = source.match(/detail\.querySelector\('\.takeover-status'\)\.textContent = (.*);/)[1];
const status = {};
// Without Fenbase the ready agents are the active takeover agents (FEN-1341).
const activeTakeoverAgents = new Set();
const context = vm.createContext({
  detail: {querySelector: () => status},
  activeTakeoverAgents, readyAgents: activeTakeoverAgents,
  route: {status: 'model_unavailable'},
  labels: {model_unavailable: "[[i18n:ui.selected_model_unavailable]]"},
  enabled: true,
  agent: {cloudSupported: true},
});
vm.runInContext(`detail.querySelector('.takeover-status').textContent = ${expression}`, context);
assert.equal(status.textContent, "[[i18n:ui.selected_model_unavailable]]");
console.log('PASS unavailable model takes precedence over stale takeover preference');
const disabledExpression=source.match(/button\.disabled=(.*);/)[1];
for(const route of [undefined,{status:'configuration_failed'},{status:'configured'}]){
 const button={};const state=vm.createContext({button,takeoverChanging:false,takeoverSelectionKnown:true,enabled:false,cloud:true,agent:{cloudSupported:true},route});
 vm.runInContext('button.disabled='+disabledExpression,state);
 assert.equal(button.disabled,false,'cloud placement must remain selectable while preparation recovers');
}
console.log('PASS cloud placement is independent of model/preparation readiness');
