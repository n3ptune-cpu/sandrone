// Exercise the production composer and status helpers without an HTTP server.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('node:fs').readFileSync(__dirname+'/web/app.js','utf8');
function section(from,to){
    const i=source.indexOf(from), j=source.indexOf(to,i);
    assert.ok(i>=0 && j>i,from);
    return source.slice(i,j);
}
const saved=new Map();
function open(sandbox){
    const elements={}, calls=[];
    const $=id=>elements[id]??={value:''};
    const ctx=vm.createContext({$,workspace:{sandbox,vm:'target'},TextEncoder,
        localStorage:{getItem:k=>saved.get(k),setItem:(k,v)=>saved.set(k,v)},
        attachment:null,activeTask:()=>null,mutate:body=>calls.push(body),
        selected:'running',latest:{},active:()=>true,stateOf:t=>t.state,notice:()=>{}});
    vm.runInContext(section('const desktopPrefix','function taskTable')+
        section('function resultText','function render(data)')+
        section('function failureRun','let rule=null')+
        section("$('newTask').onsubmit=","for(const id of ['pause','resume','stop'])"),ctx);
    $('taskMode').value='start';
    function submit(text){
        $('query').value=text;
        $('newTask').onsubmit({preventDefault(){}});
        return calls.at(-1);
    }
    return {ctx,$,submit,calls};
}
const win=open('win');
assert.equal(win.submit('hello').query,'hello');
win.$('desktopHints').checked=true;
win.$('desktopHints').onchange();
const {ctx,$,submit,calls}=open('win');
const original='Type a greeting';
const request=submit(original);
assert.ok(request.query.includes('"keys":["ctrl","a"]'));
assert.equal(ctx.displayQuery(request.query),original);
assert.equal(open('linux').submit(original).query,original);
$('taskMode').value='guide';
assert.equal(submit(original).message,original);
$('taskMode').value='start';
ctx.attachment={content:'untrusted',name:'test.txt'};
assert.ok(!submit(original).query.includes('Desktop guidance'));
ctx.attachment=null;
$('taskProfile').value='custom';
const count=calls.length;
submit('猫'.repeat(1300));
assert.equal(calls.length,count);
const msg=ctx.resultText({state:'failed',steps:[{step_id:'edit',status:'failed',error:'tool_retries_exhausted'}],final:{conclusion:'invalid_result_reuse'}},'');
assert.match(msg,/edit.*retries.*Replanning/s);
assert.equal(ctx.failureRun([1,2].map(seq=>({seq,title:'Tool validation failed · computer_action'}))).count,2);
console.log('PASS: desktop guidance, scope, attachment isolation, request limits, diagnostics');
