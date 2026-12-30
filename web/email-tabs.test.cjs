const test=require('node:test'),assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
function harness(route,configured,aliases=[]){
 class Node{constructor(){this.children=[];this.dataset={};this.attrs={};this.nodes=new Map();this.classList={toggle(){},add(){},contains(){return false}};}addEventListener(k,fn){this['on'+k]=fn}append(...n){this.children.push(...n)}replaceWith(){}matches(){return false}closest(){return this}setAttribute(k,v){this.attrs[k]=v}getAttribute(k){return this.attrs[k]}removeAttribute(k){delete this.attrs[k]}querySelector(k){if(!this.nodes.has(k))this.nodes.set(k,new Node());return this.nodes.get(k)}}
 const nodes=new Map(),listeners=new Map(),created=[];let prompts=0,calls=0;
 const location={hash:'#'+route};
 const window={LiteCPFeatures:{navigate(){},render(){}},addEventListener(k,fn){if(!listeners.has(k))listeners.set(k,[]);listeners.get(k).push(fn)},LiteCPDialogs:{async confirm(){prompts++;return true}}};
 const cp={escapeHTML:value=>String(value).replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll('"',"&quot;"),state:()=>({mailAliases:aliases,system:{webmailAvailable:configured},settings:{}}),api:async()=>{calls++;return {configured}},navigate(route){location.hash='#'+route;(listeners.get('hashchange')||[]).forEach(fn=>fn())}};window.LiteCP=cp;
 const document={createElement:()=>{const node=new Node();created.push(node);return node},querySelector(k){if(!nodes.has(k))nodes.set(k,new Node());return nodes.get(k)}};
 class FormData {constructor(form){this.fields=form.elements}get(key){return this.fields[key].value}}
 vm.runInNewContext(fs.readFileSync(__dirname+'/email-tabs.js','utf8'),{window,document,location,FormData});
 return {location,cp,forward:created[0],get forwardList(){return created[1].innerHTML},get title(){return document.querySelector('[data-page-view="email"]').querySelector('h1').textContent},get prompts(){return prompts},get calls(){return calls},complete(){(listeners.get('litecp:webmail-status')||[]).forEach(fn=>fn({detail:{configured:true}}))}};
}
const settle=()=>new Promise(resolve=>setImmediate(resolve));
test('mailbox tools stay accessible while optional webmail is unconfigured',async()=>{const h=harness('email/create-mailbox',false);await settle();assert.equal(h.prompts,0);assert.equal(h.calls,0);assert.equal(h.location.hash,'#email/create-mailbox');h.complete();assert.equal(h.location.hash,'#email/create-mailbox')});
test('configured server opens Email tool without setup prompt',async()=>{const h=harness('email/domains',true);await settle();assert.equal(h.location.hash,'#email/domains');assert.equal(h.prompts,0)});
test('Configure Webmail is accessible without prompting itself',async()=>{const h=harness('email/configure-webmail',false);await settle();assert.equal(h.prompts,0);assert.equal(h.calls,0)});

test("Email Forward route opens its own page",async()=>{const h=harness("email/forward",true);await settle();assert.equal(h.title,"Email Forward");assert.equal(h.prompts,0)});

test('Email Forward lists existing rules with Edit and Delete actions',()=>{
 const h=harness('email/forward',true,[{id:'forward-1',source:'sales@example.com',destination:'owner@example.net'}]);
 assert.match(h.forwardList,/sales@example.com/);assert.match(h.forwardList,/owner@example.net/);
 assert.match(h.forwardList,/data-edit-forward="forward-1"/);assert.match(h.forwardList,/data-delete-forward="forward-1"/);
});
test('Email Forward has an empty state',()=>{assert.match(harness('email/forward',true).forwardList,/No email forwards yet/)});

function mailboxForward(){
 const aliases=[],h=harness('email/forward',true,aliases),form=h.forward,requests=[],toasts=[];
 const source=form.querySelector('[name="source"]'),choice=form.querySelector('[name="keepCopy"]');
 const status=form.querySelector('[data-forward-status]'),destination={value:'archive@example.net'};
 source.focus=choice.focus=()=>{};
 form.elements={source,destination,keepCopy:choice};
 form.reportValidity=()=>true;
 form.reset=()=>{source.value='';destination.value=''};
 const state=h.cp.state();
 state.mailboxes=[{address:'sales@example.com'}];
 h.cp.state=()=>state;
 h.cp.api=async(path,{method,body})=>{
   requests.push({path,method,...body});
   aliases[0]={id:'rule1',...body};
 };
 h.cp.refresh=async()=>{};
 h.cp.showToast=(_,message)=>toasts.push(message);
 return {
   h,choice,status,destination,requests,toasts,
   address(value){source.value=value;source.oninput();},
   submit(){return form.onsubmit({preventDefault(){}});},
   edit(){return form.children[0].onclick({target:{closest:s=>s==='[data-edit-forward]'?{dataset:{editForward:'rule1'}}:null}});},
   cancel(){form.querySelector('[data-view-forwards]').onclick();}
 };
}

test('an existing mailbox requires explicit inbox delivery and retains it on edit',async()=>{
 const ui=mailboxForward();
 assert.match(ui.h.forward.innerHTML,/name="keepCopy"[^>]*disabled/);
 assert.match(ui.h.forward.innerHTML,/Keep a copy in the inbox/);
 assert.ok(ui.choice.disabled);
 ui.address(' SALES@EXAMPLE.COM ');
 assert.equal(ui.choice.disabled,false);
 assert.ok(!ui.choice.checked);
 await ui.submit();
 assert.equal(ui.requests.length,0);
 assert.match(ui.status.textContent,/Keep a copy/);
 ui.choice.checked=true;
 ui.choice.onchange();
 assert.equal(ui.status.textContent,'');
 await ui.submit();
 assert.match(ui.h.forwardList,/Inbox \+ forward/);
 assert.match(ui.toasts[0],/stay in the inbox/);
 assert.equal(ui.choice.checked,false);
 assert.ok(ui.choice.disabled);
 await ui.edit();
 assert.equal(ui.choice.checked,true);
 assert.equal(ui.choice.disabled,false);
 ui.destination.value='second@example.net';
 await ui.submit();
 assert.deepEqual(ui.requests,[
   {path:'/api/mail/aliases',method:'POST',source:'sales@example.com',destination:'archive@example.net',keepCopy:true},
   {path:'/api/mail/aliases/rule1',method:'PUT',source:'sales@example.com',destination:'second@example.net',keepCopy:true}
 ]);
 await ui.edit();
 ui.cancel();
 assert.equal(ui.choice.checked,false);
 assert.equal(ui.choice.disabled,true);
});

test('changing to a catch-all or non-mailbox never silently removes a selected inbox copy',async()=>{
 const ui=mailboxForward();
 ui.address('*@example.com');
 assert.equal(ui.choice.disabled,true);
 ui.address('sales@example.com');
 ui.choice.checked=true;
 await ui.submit();
 await ui.edit();
 for(const source of ['*@example.com','team@example.com']){
   ui.address(source);
   assert.equal(ui.choice.checked,true);
   assert.equal(ui.choice.disabled,false);
   await ui.submit();
   assert.equal(ui.requests.length,1);
   assert.match(ui.status.textContent,/clear this option/);
 }
 ui.choice.checked=false;
 ui.choice.onchange();
 assert.equal(ui.choice.disabled,true);
 await ui.submit();
 assert.equal(ui.requests[1].keepCopy,false);
 assert.equal(ui.requests[1].source,'team@example.com');
 assert.doesNotMatch(ui.h.forwardList,/Inbox \+ forward/);
});

test('both alias forms explain catch-all priority and accept only an entire wildcard local part',()=>{
 const index=fs.readFileSync(__dirname+'/index.html','utf8');
 const alias=index.match(/<form[^>]*id="mailAliasForm"[\s\S]*?<\/form>/)[0];
 for(const html of [alias,harness('email/forward',true).forward.innerHTML]){
   assert.match(html,/\*@example\.com.*only unmatched addresses.*mailboxes and exact forwards take priority/);
   const pattern=html.match(/<input[^>]*name="source"[^>]*pattern="([^"]+)"/)[1];
   const accepts=new RegExp('^(?:'+pattern+')$','u');
   assert.ok(accepts.test('*@example.com'));
   assert.ok(accepts.test('sales+web@example.com'));
   for(const source of ['@example.com','sales*@example.com','**@example.com','*@*.example.com'])assert.ok(!accepts.test(source));
 }
});

test('Email Forward preserves the wildcard on create, edit, list and delete',async()=>{
 const aliases=[],h=harness('email/forward',true,aliases),form=h.forward,requests=[],toasts=[];
 form.elements={source:{value:'*@EXAMPLE.COM',focus(){}},destination:{value:'one@example.net'}};
 form.reportValidity=()=>true;
 form.reset=()=>{form.elements.source.value='';form.elements.destination.value=''};
 h.cp.api=async(path,{method,body})=>{
   requests.push([method,path,body?.source,body?.destination]);
   if(method==='DELETE')aliases.length=0;
   else aliases[0]={id:'catch1',...body};
 };
 h.cp.refresh=async()=>{};
 h.cp.showToast=(_,message)=>toasts.push(message);
 const click=action=>form.children[0].onclick({target:{closest:selector=>selector==='[data-'+action+'-forward]'?{dataset:{[action+'Forward']:'catch1'}}:null}});
 await form.onsubmit({preventDefault(){}});
 assert.match(h.forwardList,/\*@example\.com.*Catch-all/);
 assert.match(toasts[0],/unmatched/);
 await click('edit');
 assert.equal(form.elements.source.value,'*@example.com');
 form.elements.destination.value='two@example.net';
 await form.onsubmit({preventDefault(){}});
 assert.match(h.forwardList,/two@example\.net/);
 await click('delete');
 assert.match(h.forwardList,/No email forwards yet/);
 assert.deepEqual(requests,[
   ['POST','/api/mail/aliases','*@example.com','one@example.net'],
   ['PUT','/api/mail/aliases/catch1','*@example.com','two@example.net'],
   ['DELETE','/api/mail/aliases/catch1',undefined,undefined],
 ]);
});
