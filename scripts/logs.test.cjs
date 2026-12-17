const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const path=require('node:path');
const source=fs.readFileSync(path.join(__dirname,'../web/app.js'),'utf8');
function harness(){
  const viewer={
    children:[],
    set textContent(text){this.children=[text];},
    get textContent(){return this.children.map(node=>typeof node==='string'?node:node.textContent).join('');},
    append(node){this.children.push(node);}
  };
  const controls={'#logTarget':{value:'php'},'#logViewer code':viewer,'#logStatus':{textContent:''},'#copyLogs':{disabled:true},'#downloadLogs':{disabled:true}};
  const pending=[];
  const code=source.slice(source.indexOf('  async function loadLogs()'),source.indexOf('  function toggleSidebar()'));
  const load=vm.runInNewContext('let logRequest=0,displayedLogs=null;'+code+';loadLogs',{
    $:key=>controls[key],api:url=>new Promise((resolve,reject)=>pending.push({url,resolve,reject})),
    document:{createElement:tag=>({tag})}
  });
  return {controls,pending,load};
}
test('older source success cannot overwrite the current source',async()=>{
  const h=harness();const old=h.load();h.controls['#logTarget'].value='mail';const current=h.load();
  h.pending[1].resolve({lines:['mail entry']});await current;
  h.pending[0].resolve({lines:['old PHP entry']});await old;
  assert.equal(h.controls['#logViewer code'].textContent,'mail entry');
  assert.match(h.controls['#logStatus'].textContent,/Updated/);
  assert.equal(h.controls['#copyLogs'].disabled,false);
});
test('older request errors cannot overwrite current empty results',async()=>{
  const h=harness();const old=h.load();const current=h.load();
  h.pending[1].resolve({lines:[]});await current;
  h.pending[0].reject(Error('old failure'));await old;
  assert.equal(h.controls['#logViewer code'].textContent,'No recent entries for this source.');
  assert.doesNotMatch(h.controls['#logStatus'].textContent,/failed/);
  assert.equal(h.controls['#downloadLogs'].disabled,true);
});
test('current errors remain visible and logs are rendered as plain text',async()=>{
  const h=harness();const failed=h.load();h.pending[0].reject(Error('unavailable'));await failed;
  assert.match(h.controls['#logViewer code'].textContent,/unavailable/);
  assert.match(h.controls['#logStatus'].textContent,/Refresh failed/);
  const retry=h.load();h.pending[1].resolve({lines:['<script>alert(1)</script>']});await retry;
  assert.equal(h.controls['#logViewer code'].textContent,'<script>alert(1)</script>');
});

test('installation log highlights errors and keeps their contents as text',async()=>{
  const h=harness();
  h.controls['#logTarget'].value='installation';
  const load=h.load();
  const lines=['[INFO] Starting installation','[ERROR] <img src=x onerror=alert(1)>','[WARN] Optional check skipped'];
  assert.equal(h.pending[0].url,'/api/logs?target=installation');
  h.pending[0].resolve({lines});
  await load;
  const viewer=h.controls['#logViewer code'];
  assert.equal(viewer.textContent,lines.join('\n'));
  assert.deepEqual(viewer.children.filter(node=>typeof node!=='string'),[
    {tag:'span',className:'installation-log-error',textContent:lines[1]}
  ]);
  assert.equal(h.controls['#copyLogs'].disabled,false);
});

test('installation log explains when an older server has no saved entries',async()=>{
  const h=harness();
  h.controls['#logTarget'].value='installation';
  const load=h.load();
  h.pending[0].resolve({lines:[]});
  await load;
  assert.equal(h.controls['#logViewer code'].textContent,'No installation log has been recorded on this server.');
  assert.equal(h.controls['#downloadLogs'].disabled,true);
});

test('copy and download export displayed entries with a source-specific filename',async()=>{
  const code=source.slice(source.indexOf('  async function copyLogs()'),source.indexOf('  function toggleSidebar()'));
  const writes=[],blobs=[],revoked=[];let clicked=false,removed=false,timer;
  const link={click(){clicked=true;},remove(){removed=true;}};
  const actions=vm.runInNewContext('let displayedLogs={target:"php",text:"first\\nsecond"};'+code+';({copyLogs,downloadLogs})',{
    navigator:{clipboard:{writeText:async text=>writes.push(text)}},showToast(){},
    Blob:class{constructor(parts){blobs.push(parts.join(''));}},
    URL:{createObjectURL:()=> 'blob:test',revokeObjectURL:url=>revoked.push(url)},
    document:{createElement:()=>link,body:{append(){}}},setTimeout:fn=>{timer=fn;}
  });
  await actions.copyLogs();actions.downloadLogs();
  assert.deepEqual(writes,['first\nsecond']);assert.deepEqual(blobs,['first\nsecond\n']);
  assert.match(link.download,/^litecp-php-.*\.log$/);assert.equal(clicked,true);assert.equal(removed,true);
  timer();assert.deepEqual(revoked,['blob:test']);
});
