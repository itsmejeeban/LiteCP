const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'../web/app.js'),'utf8');
test('state refresh preserves dirty settings and updates untouched forms',()=>{
 const controls={};for(const key of ['#settingsEmail','#settingsTimezone','#settingsRetention']){const form={dataset:{}};controls[key]={value:'draft',closest:()=>form};}
 controls['#settingsEmail'].closest().dataset.dirty='true';
 const code=source.slice(source.indexOf('  function fillSettings('),source.indexOf('  function navigate('));
 const c=vm.createContext({$:key=>controls[key]});vm.runInContext(code+';this.fill=fillSettings;',c);
 c.fill({email:'saved@example.test',timezone:'UTC',backupRetention:0});
 assert.equal(controls['#settingsEmail'].value,'draft');assert.equal(controls['#settingsTimezone'].value,'UTC');assert.equal(controls['#settingsRetention'].value,0);
});

test('Test email uses only the current address without saving and prevents duplicate sends', async () => {
  const html = fs.readFileSync(require('node:path').join(__dirname, '../web/index.html'), 'utf8');
  assert.match(html, /Save email<\/button>\s*<button[^>]*id="testAdminEmail" type="button"[^>]*>Test email<\/button>/);
  assert.match(source, /#testAdminEmail"\).addEventListener\("click", testAdminEmail\)/);
  const field = {value:'', reportValidity(){return this.value.includes('@');}, focus(){}};
  const button = {disabled:false}, status = {}, calls = [];
  let resolve;
  const controls = {'#testAdminEmail':button, '#settingsEmail':field, '#adminEmailTestStatus':status};
  const context = vm.createContext({demoMode:false, $:key=>controls[key], api(path, options) {
    calls.push({path,options});
    return new Promise(done=>{resolve=done;});
  }});
  const code = source.slice(source.indexOf('  async function testAdminEmail('), source.indexOf('  async function saveSettings('));
  const send = vm.runInContext(code+'\ntestAdminEmail',context);
  await send();
  field.value='invalid';
  await send();
  assert.equal(calls.length,0);
  field.value=' draft@example.test ';
  const pending=send();
  assert.equal(button.disabled,true);
  await send();
  assert.deepEqual(JSON.parse(JSON.stringify(calls)),[{path:'/api/operations',options:{method:'POST',body:{action:'test-admin-email',settings:{emailTo:'draft@example.test'}}}}]);
  resolve({ok:true});
  await pending;
  assert.match(status.textContent,/accepted.*draft@example.test/);
  assert.equal(button.disabled,false);
  context.api=async()=>{throw new Error('Local SMTP is unavailable');};
  await send();
  assert.match(status.textContent,/failed.*Local SMTP is unavailable/);
  assert.equal(button.disabled,false);
  context.demoMode=true;
  await send();
  assert.match(status.textContent,/demo mode/);
});
