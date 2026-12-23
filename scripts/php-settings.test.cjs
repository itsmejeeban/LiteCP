const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
test('direct PHP settings route activates its page during registration',()=>{
 const source=fs.readFileSync('web/php-settings.js','utf8');
 for(const [hash,expected] of [['#php-settings',true],['#dashboard',false]]){
  const classes=new Set(),page={dataset:{},classList:{add:name=>classes.add(name)}};
  const start=source.indexOf(" page.className='page';"),end=source.indexOf(' page.innerHTML=');
  vm.runInNewContext(source.slice(start,end),{page,location:{hash}});
  assert.equal(classes.has('active'),expected);
 }
});
test('PHP settings locks all editor fields until save completes',async()=>{
 const source=fs.readFileSync('web/php-settings.js','utf8');let finish,submitted;
 const controls=Array.from({length:4},()=>({disabled:false}));const saveButton={disabled:false};
 const fields={memory_limit:{value:'256M',dataset:{}},post_max_size:{value:'128M',dataset:{inherited:'128M'}}};
 const editor={elements:{namedItem:key=>fields[key],custom:{value:''}},querySelectorAll:()=>controls,querySelector:()=>saveButton};
 const select={disabled:false,options:[{}]},picker={querySelector:()=>saveButton},status={textContent:''};
 const context=vm.createContext({editor,workerControls:{hidden:true},select,picker,status,labels:{memory_limit:'Memory',post_max_size:'POST size'},open:async()=>{},encodeURIComponent,cp:{state:()=>({sites:[{id:'qa'}]}),api:async(url,options)=>{submitted=options.body;await new Promise(done=>finish=done);}}});
 vm.runInContext(`let busy=false,active='qa';${source.slice(source.indexOf(' editor.onsubmit='),source.indexOf(" document.querySelector('#sitesTable')"))}`,context);
 const pending=editor.onsubmit({preventDefault(){}});
 assert.ok(controls.every(c=>c.disabled));assert.equal(select.disabled,true);assert.equal(submitted.settings.memory_limit,'256M');assert.equal(submitted.settings.post_max_size,undefined);assert.equal('worker' in submitted,false);
 finish();await pending;assert.ok(controls.every(c=>!c.disabled));assert.equal(select.disabled,false);assert.equal(status.textContent,'PHP settings saved.');
});
test('PHP settings unlocks fields after failed save and reports error',async()=>{
 const source=fs.readFileSync('web/php-settings.js','utf8');const controls=[{disabled:false}];const button={disabled:false};
 const editor={elements:{custom:{value:''}},querySelectorAll:()=>controls,querySelector:()=>button};const select={options:[{}]},status={};
 const context=vm.createContext({editor,workerControls:{hidden:true},select,picker:{querySelector:()=>button},status,labels:{},encodeURIComponent,cp:{state:()=>({sites:[{id:'qa'}]}),api:async()=>{throw Error('runtime failed');}}});
 vm.runInContext(`let busy=false,active='qa';${source.slice(source.indexOf(' editor.onsubmit='),source.indexOf(" document.querySelector('#sitesTable')"))}`,context);
 await editor.onsubmit({preventDefault(){}});assert.equal(controls[0].disabled,false);assert.equal(status.textContent,'runtime failed');
});

test('authorized PHP-FPM controls show effective runtime restrictions and configured values',()=>{
 const source=fs.readFileSync('web/php-settings.js','utf8');
 const elements=Object.fromEntries(['isolation','environment','runtime','functions','access-message'].map(name=>['[data-worker-'+name+']',{}]));
 const worker={querySelector:key=>elements[key]},workerControls={hidden:true};
 const esc=s=>String(s).replaceAll('&','&amp;').replaceAll('"','&quot;').replaceAll('<','&lt;').replaceAll('>','&gt;');
 const start=source.indexOf(' function renderWorkerSettings(');
 const end=source.indexOf(' function readWorkerSettings(');
 const render=vm.runInNewContext(source.slice(start,end)+';renderWorkerSettings',{worker,workerControls,esc});
 const response={
  clearEnvironment:true,
  environment:{PATH:'/usr/bin:/opt/tool"&<>'},
  environmentNames:['PATH','LANG'],
  subprocessFunctions:['exec','proc_open','shell_exec'],
  disabledFunctions:['proc_open'],
  runtimeDisabledFunctions:['exec','unrelated']
 };
 render(response,'owner');
 assert.equal(workerControls.hidden,false);
 assert.equal(elements['[data-worker-access-message]'].hidden,true);
 assert.match(elements['[data-worker-isolation]'].textContent,/clears the inherited service environment/);
 assert.match(elements['[data-worker-environment]'].innerHTML,/data-worker-variable="PATH" value="\/usr\/bin:\/opt\/tool&quot;&amp;&lt;&gt;"/);
 assert.match(elements['[data-worker-environment]'].innerHTML,/data-worker-variable="LANG" value=""/);
 assert.match(elements['[data-worker-functions]'].innerHTML,/value="proc_open" data-worker-function checked/);
 assert.doesNotMatch(elements['[data-worker-functions]'].innerHTML,/value="exec" data-worker-function checked/);
 assert.equal(elements['[data-worker-runtime]'].textContent,'The runtime disables exec.');
 render({...response,runtimeDisabledFunctions:null});
 assert.match(elements['[data-worker-runtime]'].textContent,/could not verify/);
 render({...response,runtimeDisabledFunctions:[]});
 assert.match(elements['[data-worker-runtime]'].textContent,/reports no disabled functions/);
 render({...response,ownerEnvironment:{PATH:'/owner/bin'},ownerDisabledFunctions:['shell_exec']}, 'hosting');
 assert.equal(workerControls.hidden,false);
 assert.doesNotMatch(elements['[data-worker-environment]'].innerHTML,/data-worker-variable="PATH"/);
 assert.match(elements['[data-worker-environment]'].innerHTML,/\/owner\/bin.*Set by the panel administrator/);
 assert.match(elements['[data-worker-runtime]'].textContent,/administrator disables shell_exec/);
 render(undefined,'restricted');
 assert.equal(workerControls.hidden,true);
 assert.equal(elements['[data-worker-access-message]'].hidden,false);
 assert.equal(elements['[data-worker-access-message]'].textContent,'These settings are available to the panel owner and to hosting users for their assigned website.');
 assert.equal(elements['[data-worker-environment]'].innerHTML,'');
 assert.equal(elements['[data-worker-functions]'].innerHTML,'');
 assert.match(source,/<details data-worker-settings><summary>PHP-FPM worker environment and subprocesses<\/summary>/);
 render(undefined);
 assert.equal(workerControls.hidden,true);
 assert.match(elements['[data-worker-access-message]'].textContent,/Check for LiteCP updates/);
 render(response);
 assert.equal(workerControls.hidden,false);
});

test('saving PHP-FPM settings submits the displayed environment and checked functions only',async()=>{
 const source=fs.readFileSync('web/php-settings.js','utf8');
 const code=source.slice(source.indexOf(' function readWorkerSettings('),source.indexOf(' async function open('));
 const submit=source.slice(source.indexOf(' editor.onsubmit='),source.indexOf(" document.querySelector('#sitesTable')"));
 const fields=[{dataset:{workerVariable:'PATH'},value:'/usr/local/bin:/usr/bin'}, {dataset:{workerVariable:'LANG'},value:''}];
 const checked=[{value:'proc_open'}];
 const worker={querySelectorAll:selector=>selector==='[data-worker-variable]'?fields:checked},workerControls={hidden:false};
 const status={};
 let body;
 const context={
  worker,workerControls,status,labels:{},
  editor:{elements:{custom:{value:'output_buffering = 4096'}},querySelectorAll:()=>[]},
  picker:{querySelector:()=>({})},
  select:{options:[{}]},
  cp:{state:()=>({sites:[{id:'qa'}]}),api:async(url,options)=>{
   assert.equal(url,'/api/sites/php-settings?siteId=qa');
   assert.equal(options.method,'PUT');
   body=JSON.parse(JSON.stringify(options.body));
  }},
  open:async()=>{}
 };
 vm.runInNewContext("let busy=false,active='qa';"+code+submit,context);
 await context.editor.onsubmit({preventDefault(){}});
 assert.deepEqual(body,{settings:{},custom:'output_buffering = 4096',worker:{environment:{PATH:'/usr/local/bin:/usr/bin'},disabledFunctions:['proc_open']}});
 fields[0].value='';
 checked.length=0;
 await context.editor.onsubmit({preventDefault(){}});
 assert.deepEqual(body.worker,{environment:{},disabledFunctions:[]});
});
test('PHP.ini opens the assigned website and registers fixed approved checks', async () => {
 const node = (selectors = {}, fields = {}) => ({
  querySelector: selector => selectors[selector],
  insertAdjacentHTML() {},
  ...fields
 });
 const controls = node({
  '[data-worker-custom]': node(),
  '[data-add-variable]': node()
 });
 let toggle;
 const disclosure = node({
  '[data-worker-access-message]': node(),
  '[data-worker-environment]': node(),
  '[data-worker-functions]': node(),
  '[data-worker-isolation]': node(),
  '[data-worker-runtime]': node(),
  '[data-worker-controls]': controls
 }, {
  open: false,
  addEventListener(event, callback) {
   assert.equal(event, 'toggle');
   toggle = callback;
  }
 });
 const registration = node();
 const approvedStatus = node();
 const approvedList = node();
 const approvedSelect = node({}, {value: 'approved'});
 const approvedButton = node();
 const approvedForm = node({button: approvedButton}, {elements: {templateId: approvedSelect}});
 const checks = node({
  '[data-check-status]': node(),
  '[data-check-list]': node(),
  '[data-check-create]': node({}, {reset() {}}),
  '[data-check-registration]': registration,
  '[data-approved-check-status]': approvedStatus,
  '[data-approved-check-list]': approvedList,
  '[data-use-approved-check]': approvedForm
 });
 const editor = node({'[data-worker-settings]': disclosure, '[data-worker-controls]': controls}, {
  hidden: true,
  elements: {custom: {value: ''}},
  parentElement: node({'[data-php-checks]': checks})
 });
 const status = node();
 const fields = node();
 const contextLabel = node();
 const select = node({}, {value: 'assigned', options: [{value: 'assigned'}]});
 const page = node({
  '[data-picker]': node({select, button: node()}),
  '[data-editor]': editor,
  '[data-status]': status,
  '[data-fields]': fields,
  '[data-context]': contextLabel,
  '[data-supported-custom]': node()
 }, {dataset: {}, classList: {add() {}}});

 const state = {accessRole: 'hosting', sites: [{id: 'assigned', domain: 'site.example'}]};
 const requests = [];
 const approved = {id: 'approved', name: 'Approved readiness'};
 const directCheck = {id: 'registered', name: 'Worker readiness'};
 const linkedCheck = {id: 'linked', name: approved.name, templateId: approved.id};
 let registered = [directCheck];
 let catalog = [approved];
 const cp = {
  escapeHTML: String,
  state: () => state,
  hostingTools: {},
  navigate(route) { this.hostingTools[route](state); },
  async api(path, options) {
   requests.push({path, options: options && JSON.parse(JSON.stringify(options))});
   if (path.startsWith('/api/sites/php-settings?')) {
    return {workerAccess: state.accessRole, worker: {clearEnvironment: true}, version: '8.3'};
   }
   if (path.includes('/php-health/templates?')) {
    if (options?.method === 'PUT') catalog = [...catalog, {id: 'second-approval', name: options.body.name}];
    if (options?.method === 'DELETE') catalog = catalog.filter(item => !path.endsWith('&id=' + item.id));
    return catalog;
   }
   if (options?.method === 'POST' && path.includes('/php-health/register?')) {
    registered = [...registered, linkedCheck];
    return {ok: true};
   }
   if (options?.method === 'DELETE' && path.includes('/php-health/register?')) {
    registered = registered.filter(item => item !== linkedCheck);
    return {ok: true};
   }
   if (path.includes('/php-health/run?')) return {status: 'passed'};
   return registered;
  }
 };
 const document = node({
  '.main-content': {append() {}},
  '.nav': {append() {}},
  '#sitesTable': {addEventListener() {}}
 }, {createElement: tag => tag === 'section' ? page : node({}, {dataset: {}})});
 const vmContext = vm.createContext({
  window: {
   LiteCP: cp,
   LiteCPFeatures: {render() {}},
   LiteCPDialogs: {
    async prompt(_message, name) { return name; },
    async confirm() { return true; }
   }
  },
  document,
  location: {hash: '#php-settings'}
 });
 for (const file of ['web/php-worker-tools.js', 'web/php-settings.js']) {
  vm.runInContext(fs.readFileSync(file, 'utf8'), vmContext, {filename: file});
 }
 await new Promise(resolve => setImmediate(resolve));

 assert.deepEqual(requests.map(item => item.path), [
  '/api/sites/php-settings?siteId=assigned',
  '/api/sites/php-health?siteId=assigned',
  '/api/sites/php-health/templates?siteId=assigned'
 ]);
 assert.equal(editor.hidden, false);
 assert.equal(status.textContent, '');
 assert.equal(contextLabel.textContent, 'site.example · PHP 8.3');
 assert.match(fields.innerHTML, /name="memory_limit"/);
 assert.equal(registration.hidden, true);
 assert.equal(checks.hidden, true);
 disclosure.open = true;
 toggle();
 assert.equal(checks.hidden, false);
 assert.match(checks.querySelector('[data-check-list]').innerHTML, /data-run-check="registered"/);
 const list = checks.querySelector('[data-check-list]');
 assert.doesNotMatch(list.innerHTML, /data-remove-check|data-approve-check/);
 assert.equal(approvedForm.hidden, false);
 assert.match(approvedSelect.innerHTML, /<option value="approved">Approved readiness<\/option>/);
 await approvedForm.onsubmit({preventDefault() {}});
 assert.deepEqual(requests.at(-3), {
  path: '/api/sites/php-health/register?siteId=assigned',
  options: {method: 'POST', body: {id: 'approved'}}
 });
 assert.equal(approvedForm.hidden, true);
 assert.match(approvedStatus.textContent, /All approved checks are registered/);
 assert.match(list.innerHTML, /data-run-check="linked"/);
 assert.match(list.innerHTML, /data-remove-check="linked"/);

 const click = async (element, selector, dataset) => {
  const button = {dataset};
  await element.onclick({target: {closest: query => query === selector ? button : null}});
 };
 await click(list, '[data-run-check]', {runCheck: 'linked'});
 assert.deepEqual(requests.at(-1), {
  path: '/api/sites/php-health/run?siteId=assigned',
  options: {method: 'POST', body: {id: 'linked'}}
 });
 assert.match(checks.querySelector('[data-check-status]').textContent, /Check passed/);
 await click(list, '[data-remove-check]', {removeCheck: 'linked'});
 assert.deepEqual(requests.at(-3), {
  path: '/api/sites/php-health/register?siteId=assigned&id=linked',
  options: {method: 'DELETE'}
 });
 assert.equal(approvedForm.hidden, false);

 registered = [...registered, linkedCheck];
 state.accessRole = 'owner';
 cp.hostingTools['php-settings'](state);
 await new Promise(resolve => setImmediate(resolve));
 assert.equal(registration.hidden, false);
 assert.equal(approvedForm.hidden, true);
 assert.equal(approvedList.hidden, false);
 assert.match(list.innerHTML, /data-approve-check="registered"/);
 assert.doesNotMatch(list.innerHTML, /data-approve-check="linked"/);
 await click(list, '[data-approve-check]', {approveCheck: 'registered', checkName: 'Worker readiness'});
 assert.deepEqual(requests.at(-3), {
  path: '/api/sites/php-health/templates?siteId=assigned',
  options: {method: 'PUT', body: {id: 'registered', name: 'Worker readiness'}}
 });
 assert.match(approvedList.innerHTML, /data-revoke-approval="second-approval"/);
 await click(approvedList, '[data-revoke-approval]', {revokeApproval: 'approved'});
 assert.deepEqual(requests.at(-3), {
  path: '/api/sites/php-health/templates?siteId=assigned&id=approved',
  options: {method: 'DELETE'}
 });
 assert.doesNotMatch(list.innerHTML, /data-run-check="linked"/);
 assert.match(list.innerHTML, /Approval revoked/);
 disclosure.open = false;
 toggle();
 assert.equal(checks.hidden, true);
});
