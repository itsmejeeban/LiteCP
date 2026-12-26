const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { normalizePath, kind, prepareEntries,editableFile,htmlFile,extractableFile,uploadBatches,isWebRootPath,allowsFileAction,canTransferFiles,canReplaceArchiveFiles,restorePath } = require('../web/file-manager.js');

function fileManagerURLFor(role) {
  const app = fs.readFileSync(path.join(__dirname,'../web/app.js'),'utf8');
  const code = app.slice(app.indexOf('  function fileManagerURL('),app.indexOf('  async function loadFiles()'));
  return vm.runInNewContext(code+';fileManagerURL',{URLSearchParams,currentState:{accessRole:role}});
}

test('address and destination paths stay relative to the website root', () => {
  assert.equal(normalizePath('/public/wp-content/uploads/'), 'wp-content/uploads');
  assert.equal(normalizePath('/public'), '');
  assert.equal(normalizePath(''), '');
  assert.equal(normalizePath('assets/icons'), 'assets/icons');
  for (const path of ['../etc', 'assets/../../etc', 'assets\\secret', 'assets/\0secret', 'assets/\nsecret']) {
    assert.throws(() => normalizePath(path));
  }
});

const entries = [
  {name:'file10.txt',path:'file10.txt',type:'file',size:10,modified:'2026-10-20'},
  {name:'file2.txt',path:'file2.txt',type:'file',size:20,modified:'2026-10-21'},
  {name:'.env',path:'.env',type:'file',size:30,modified:'2026-10-22'},
  {name:'uploads',path:'uploads',type:'directory',size:0,modified:'2026-10-19'}
];

test('filtering and natural sorting preserve directories first and source data', () => {
  const original = structuredClone(entries);
  assert.deepEqual(prepareEntries(entries,'',false,'name',false).map(x=>x.name), ['uploads','file2.txt','file10.txt']);
  assert.deepEqual(prepareEntries(entries,'FILE',true,'size',true).map(x=>x.name), ['file2.txt','file10.txt']);
  assert.equal(prepareEntries(entries,'',true,'modified',true)[0].name, 'uploads');
  assert.equal(prepareEntries(entries,'',true,'modified',true)[1].name, '.env');
  assert.deepEqual(prepareEntries(entries,'no-match',true,'name',false), []);
  assert.deepEqual(entries, original);
});

test('file type labels use the final extension and support folders', () => {
  assert.equal(kind({name:'uploads',type:'directory'}), 'Folder');
  assert.equal(kind({name:'backup.TAR.GZ',type:'file'}), 'Archive');
  assert.equal(kind({name:'photo.WEBP',type:'file'}), 'Image');
  assert.equal(kind({name:'index.php',type:'file'}), 'PHP file');
  assert.equal(kind({name:'LICENSE',type:'file'}), 'File');
});

test('right-click edit targets text files while media stays view-only',()=>{
 for(const name of ['index.php','page.html','style.css','app.js','settings.json','README'])assert.equal(editableFile({name,type:'file'}),true,name);
 for(const name of ['photo.jpg','image.png','document.pdf','archive.zip','font.woff2'])assert.equal(editableFile({name,type:'file'}),false,name);
 assert.equal(editableFile({name:'folder',type:'directory'}),false);
 assert.equal(htmlFile({name:'page.HTML',type:'file'}),true);
 assert.equal(htmlFile({name:'index.php',type:'file'}),false);
 for(const name of ['archive.zip','archive.tar','archive.tar.gz','archive.tgz','archive.tar.bz2','archive.tbz2'])assert.equal(extractableFile({name,type:'file'}),true,name);
});

test('home-based paths reject other accounts and retain public_html', () => {
  const home='/home/litecp/example.test';
  assert.equal(normalizePath(home+'/public_html/index.php',home),'public_html/index.php');
  assert.equal(normalizePath(home+'/private/settings.php',home),'private/settings.php');
  assert.equal(normalizePath(home,home),'');
  assert.equal(normalizePath('public_html',home),'public_html');
  for(const value of ['/etc/passwd','/home/litecp/other.test',home+'2/public_html',home+'/../other.test'])assert.throws(()=>normalizePath(value,home));
});

test('hosting file operations use home scope while administrator requests keep their paths', () => {
  const homeURL = fileManagerURLFor('hosting'), adminURL = fileManagerURLFor('admin');
  assert.equal(homeURL('/api/files/upload'),'/api/files/upload?scope=home');
  assert.equal(homeURL('/api/files/permissions'),'/api/files/permissions?scope=home');
  assert.equal(adminURL('/api/files/upload'),'/api/files/upload');
  const request = new URL(homeURL('/api/files/content',{siteId:'my site',path:'private/config & env.php'}),'https://panel.test');
  assert.equal(request.searchParams.get('siteId'),'my site');
  assert.equal(request.searchParams.get('path'),'private/config & env.php');
  assert.equal(request.searchParams.get('scope'),'home');
});

test('private file actions include copy and extract while structural folders stay protected', () => {
  const home = {hostingHome:true,publicPath:'public_html',path:''};
  const privateFile = {path:'settings.php'};
  const publicFile = {path:'public_html/index.php'};
  assert.equal(isWebRootPath(home,'public_html',true),true);
  assert.equal(isWebRootPath(home,'public_html'),false);
  assert.equal(isWebRootPath(home,'public_html_extra/main.php'),false);
  for (const action of ['upload','new-folder','new-file','edit','download','copy','move','rename','delete','archive','extract']) {
    assert.equal(allowsFileAction(home,action,[privateFile]),true,action);
    assert.equal(allowsFileAction(home,action,[publicFile]),true,action);
  }
  for (const action of ['copy','move','rename','delete','archive']) {
    for (const path of ['','public_html','public_ftp','tmp']) {
      assert.equal(allowsFileAction(home,action,[privateFile,{path}]),false,action+' '+path);
    }
    assert.equal(allowsFileAction(home,action,[{path:'tmp/own.txt'}]),true,action);
  }
  assert.equal(allowsFileAction(home,'copy',[privateFile,publicFile]),true);
});

test('hosting can change permissions for one non-structural entry even after removing owner access', () => {
  const home = {hostingHome:true,publicPath:'public_html'};
  const privateFile = {path:'private/settings.php',type:'file',mode:'0000'};
  const privateFolder = {path:'private',type:'directory',mode:'0000'};
  const publicFile = {path:'public_html/index.php',type:'file',mode:'0640'};
  for (const entry of [privateFile,privateFolder,publicFile]) assert.equal(allowsFileAction(home,'chmod',[entry]),true);
  assert.equal(allowsFileAction(home,'chmod',[privateFile,publicFile]),false);
  assert.equal(allowsFileAction(home,'chmod',[]),false);
  for (const path of ['','public_html','public_ftp','tmp','.litecp-locked','private/.litecp-managed/settings.php']) {
    assert.equal(allowsFileAction(home,'chmod',[{path}]),false,path);
  }
  for (const action of ['download','view','edit','html-edit','extract','copy','move','rename','delete','archive']) {
    assert.equal(allowsFileAction(home,action,[privateFile]),false,action);
    assert.equal(allowsFileAction(home,action,[privateFolder]),false,action);
    assert.equal(allowsFileAction(home,action,[publicFile]),true,action);
  }
  assert.equal(allowsFileAction({},'chmod',[privateFile]),true);
});

test('copy and move destinations accept private folders, public folders and the website home', () => {
  const home={hostingHome:true,publicPath:'public_html'};
  for (const action of ['copy','move']) {
    assert.equal(canTransferFiles(home,['private/folder'],'public_html',action),true);
    assert.equal(canTransferFiles(home,['public_html/site.txt','private/settings.txt'],'',action),true);
    assert.equal(canTransferFiles(home,['public_html/site.txt'],'private',action),true);
    assert.equal(canTransferFiles(home,['private/folder'],'private',action),false);
    assert.equal(canTransferFiles(home,['private/nested/report.txt'],'private/nested',action),false);
    assert.equal(canTransferFiles(home,['private/folder'],'private/folder',action),false);
    assert.equal(canTransferFiles(home,['private/folder'],'private/folder/subfolder',action),false);
    assert.equal(canTransferFiles(home,['tmp'],'private',action),false);
    assert.equal(canTransferFiles(home,[],'private',action),false);
  }
});

test('scoped archive replacement requires a public source and public destination', () => {
  const home={hostingHome:true,publicPath:'public_html'};
  assert.equal(canReplaceArchiveFiles(home,'public_html/files.zip','public_html'),true);
  assert.equal(canReplaceArchiveFiles(home,'public_html/files.zip','public_html/uploads'),true);
  assert.equal(canReplaceArchiveFiles(home,'private/files.zip','public_html'),false);
  assert.equal(canReplaceArchiveFiles(home,'public_html/files.zip','private'),false);
  assert.equal(canReplaceArchiveFiles(home,'private/files.zip',''),false);
  assert.equal(canReplaceArchiveFiles(home,'public_html_backup/files.zip','public_html'),false);
  assert.equal(canReplaceArchiveFiles({},'files.zip','extract'),true);
});

test('a hosting Trash restore path supports private records and retains legacy public scope', () => {
  const home={home:'/home/litecp/fixture.test',hostingHome:true,publicPath:'public_html'};
  const privateItem={trashId:'home_0123456789abcdef'}, publicItem={trashId:'home_legacy'};
  assert.equal(restorePath(home,privateItem,'  '),'');
  assert.equal(restorePath(home,privateItem,home.home+'/private/renamed.txt'),'private/renamed.txt');
  assert.equal(restorePath(home,privateItem,'public_html/renamed.txt'),'public_html/renamed.txt');
  assert.equal(restorePath(home,publicItem,'public_html/renamed.txt'),'public_html/renamed.txt');
  assert.throws(()=>restorePath(home,publicItem,'private/renamed.txt'),/public_html/);
  assert.throws(()=>restorePath(home,privateItem,home.home),/file or folder name/);
  assert.throws(()=>restorePath(home,privateItem,'/home/litecp/other.test/private.txt'),/inside this website home/);
});

test('a scoped hosting upload streams one request per file', () => {
  const files = [{name:'one.txt',size:10},{name:'two.txt',size:20}];
  assert.deepEqual(uploadBatches(files,true),[[files[0]],[files[1]]]);
  assert.deepEqual(uploadBatches(files),[files]);
});

test('permission sorting compares octal modes in both directions', () => {
  const files=[{name:'b',type:'file',mode:'0750'},{name:'c',type:'file',mode:'0600'},{name:'a',type:'file',mode:'0640'}];
  assert.deepEqual(prepareEntries(files,'',true,'mode',false).map(x=>x.mode),['0600','0640','0750']);
  assert.deepEqual(prepareEntries(files,'',true,'mode',true).map(x=>x.mode),['0750','0640','0600']);
});

test('combined download navigates directly with encoded selection and bounds URL size', () => {
  const fs=require('node:fs'),vm=require('node:vm');
  const source=fs.readFileSync(require('node:path').join(__dirname,'../web/file-manager.js'),'utf8');
  const start=source.indexOf('      const params=new URLSearchParams({siteId:activeSite})');
  const end=source.indexOf('    if(name==="upload-url")',start);
  const code=source.slice(start,end).replace(/\n    }\s*$/, '');
  let assigned;
  const sandbox={URLSearchParams,cp:{fileManagerURL:fileManagerURLFor('hosting')},activeSite:'site id',items:[{path:'folder/a & ü.txt'},{path:'folder/b.txt'}],window:{location:{assign:url=>{assigned=url;}}}};
  const run=()=>vm.runInNewContext('(function(){'+code+'})()',sandbox);
  run();
  const url=new URL(assigned,'https://panel.test');
  assert.equal(url.pathname,'/api/files/download-selected');
  assert.equal(url.searchParams.get('siteId'),'site id');
  assert.equal(url.searchParams.get('scope'),'home');
  assert.deepEqual(url.searchParams.getAll('paths'),['folder/a & ü.txt','folder/b.txt']);
  assigned=undefined;sandbox.items=[{path:'a'.repeat(8100)},{path:'b'}];
  assert.throws(run,/Select fewer files/);assert.equal(assigned,undefined);
});

test('full download action accepts multiple files and keeps single-item actions guarded', async () => {
  const fs=require('node:fs'),vm=require('node:vm');
  const source=fs.readFileSync(require('node:path').join(__dirname,'../web/file-manager.js'),'utf8');
  const start=source.indexOf('  async function action(name)');
  const code=source.slice(start,source.indexOf('  async function showTrash()',start));
  let assigned;
  let items=[{path:'folder/a.txt',type:'file'},{path:'folder/b.txt',type:'file'}];
  const sandbox={URLSearchParams,encodeURIComponent,listing:{trash:false},closeMenu(){},picked:()=>items,siteID:()=> 'test-site',cp:{path:()=> 'folder',demo:false,fileManagerURL:fileManagerURLFor('admin')},window:{location:{assign:url=>{assigned=url;}}}};
  const action=vm.runInNewContext(code+';action',sandbox);
  await action('download');
  assert.deepEqual(new URL(assigned,'https://panel.test').searchParams.getAll('paths'),['folder/a.txt','folder/b.txt']);
  assigned=undefined;await action('rename');assert.equal(assigned,undefined);
  items=[{path:'folder/a.txt',type:'file'}];await action('download');
  assert.match(assigned,/^\/api\/files\/download\?/);
  assigned=undefined;items=[];
  await assert.rejects(action('download'),/Select files/);assert.equal(assigned,undefined);
  items=[{path:'folder',type:'directory'},{path:'folder/a.txt',type:'file'}];
  await assert.rejects(action('download'),/Compress for folders/);
  items=Array.from({length:251},(_,i)=>({path:`${i}.txt`,type:'file'}));
  await assert.rejects(action('download'),/at most 250/);
});

const manualFolder = {type:'directory',path:'backups/manual',manualBackupFolder:true};

async function deleteSelection({items=[manualFolder],site='site-one',role,listing={},currentPath='backups',result={moved:2,skipped:1}}={}) {
  const source=fs.readFileSync(path.join(__dirname,'../web/file-manager.js'),'utf8');
  const start=source.indexOf('  async function action(name)');
  const code=source.slice(start,source.indexOf('  async function showTrash()',start));
  const ui={dialogs:[],requests:[],toasts:[],refreshes:0};
  const sandbox={
    listing:{siteId:'site-one',publicPath:'public_html',path:'backups',...listing},
    allowsFileAction,selected:new Set(),folders:new Map(),folderErrors:new Map(),
    closeMenu(){},picked:()=>items,siteID:()=>site,
    cp:{
      state:()=>({accessRole:role}),path:()=>currentPath,fileManagerURL:fileManagerURLFor(role),
      api:async (url,request)=>{ui.requests.push([url,JSON.parse(JSON.stringify(request))]);return result;},
      showToast:(...args)=>ui.toasts.push(args)
    },
    openDialog:options=>ui.dialogs.push(options),pathList:(_,entries)=>entries.map(entry=>entry.path).join(' '),
    refresh:async()=>{ui.refreshes++;},
  };
  const action=vm.runInNewContext(code+';action',sandbox);
  await action('delete');
  return ui;
}

test('Delete on the managed manual backup folder requires explicit consent and reports skipped items', async () => {
  const ui=await deleteSelection();
  assert.equal(ui.requests.length,0);
  const [dialog]=ui.dialogs;
  assert.equal(dialog.danger,true);
  assert.equal(dialog.submit,'Move to Trash');
  assert.match(dialog.fields,/backups\/manual/);
  assert.match(dialog.description,/completed local-only.*folder.*remote copies.*unfinished.*restore.*permanently.*free disk space/i);
  await dialog.perform();
  assert.deepEqual(ui.requests,[['/api/files',{method:'DELETE',body:{siteId:'site-one',path:'backups/manual',trashLocalBackups:true}}]]);
  assert.match(ui.toasts[0][1],/Moved 2 backups to Trash.*Skipped 1 item\./);
  assert.equal(ui.refreshes,1);
  const empty=await deleteSelection({result:{moved:0,skipped:0}});
  await empty.dialogs[0].perform();
  assert.match(empty.toasts[0][1],/No completed local-only backups moved/);
  assert.equal(empty.refreshes,1);
});

test('manual backup Trash action blocks mixed, stale, unauthorized or misidentified selections', async () => {
  const mixed=await deleteSelection({items:[{type:'file',path:'backups/notes.txt'},manualFolder]});
  assert.equal(mixed.dialogs.length,0);
  assert.equal(mixed.requests.length,0);
  assert.match(mixed.toasts[0][1],/Select only backups\/manual/);
  for (const options of [
    {role:'hosting',listing:{hostingHome:true}}, {role:'operator'}, {listing:{publicPath:''}},
    {items:[{type:'directory',path:'backups/manual'}]}, {site:'server-explorer'}
  ]) {
    const ui=await deleteSelection(options);
    assert.equal(ui.dialogs.length,0);
    assert.equal(ui.requests.length,0);
  }
  await assert.rejects(deleteSelection({site:'site-two'}),/Refresh/);
  await assert.rejects(deleteSelection({currentPath:'other'}),/Refresh/);
  await assert.rejects(deleteSelection({items:[{...manualFolder,path:'backups/scheduled'}]}),/Refresh/);
});

test('ordinary folders named manual in public and legacy roots retain the normal Trash request', async () => {
  for (const [publicPath,entryPath] of [['public_html','public_html/backups/manual'],['','backups/manual']]) {
    const ui=await deleteSelection({listing:{publicPath},items:[{type:'directory',path:entryPath}]});
    assert.equal(ui.dialogs[0].title,'Trash');
    await ui.dialogs[0].perform();
    assert.deepEqual(ui.requests,[['/api/files',{method:'DELETE',body:{siteId:'site-one',path:entryPath}}]]);
  }
});

test('Trash toolbar exposes permanent deletion only for a selection and resets outside Trash', () => {
  const fs=require('node:fs'),vm=require('node:vm');
  const source=fs.readFileSync(require('node:path').join(__dirname,'../web/file-manager.js'),'utf8');
  const start=source.indexOf('  function syncSelection()');
  const code=source.slice(start,source.indexOf('    $("#fmInspector")',start))+'}\nsyncSelection';
  const deleteTool={dataset:{fmAction:'delete'},lastElementChild:{textContent:'Delete'},disabled:true};
  const restoreTool={dataset:{fmAction:'restore-items'},disabled:true};
  const state={listing:{trash:true},items:[{type:'file',size:1}]};
  const sandbox={page:{querySelector:()=>deleteTool,querySelectorAll:()=>[deleteTool,restoreTool]},$:()=>({}),picked:()=>state.items,cp:{formatBytes:()=>''},siteID:()=>'',editableFile:()=>false,htmlFile:()=>false,extractableFile:()=>false};
  Object.defineProperty(sandbox,'listing',{get:()=>state.listing});
  const sync=vm.runInNewContext(code,sandbox);
  sync();
  assert.equal(deleteTool.dataset.fmAction,'purge-items');
  assert.equal(deleteTool.lastElementChild.textContent,'Delete permanently');
  assert.equal(deleteTool.disabled,false);
  assert.equal(restoreTool.disabled,false);
  state.items=[];sync();assert.equal(deleteTool.disabled,true);
  state.listing={trash:false};state.items=[{type:'file',size:1}];sync();
  assert.equal(deleteTool.dataset.fmAction,'delete');
  assert.equal(deleteTool.lastElementChild.textContent,'Delete');
  assert.equal(deleteTool.disabled,false);
  assert.equal(restoreTool.disabled,true);
});

test('search discards responses from a previous website and older request', async () => {
  const fs=require('node:fs'),vm=require('node:vm');
  const source=fs.readFileSync(require('node:path').join(__dirname,'../web/file-manager.js'),'utf8');
  const code=source.slice(source.indexOf('  async function searchFiles()'),source.indexOf('  async function editFile('));
  const pending=[],shown=[],controls={'#cpfmSearchInput':{value:'one'},'#cpfmSearchScope':{value:'all'},'#showHidden':{checked:false}};
  let current='site1';
  const search=vm.runInNewContext('let searchRequest=0;'+code+';searchFiles',{listing:null,URLSearchParams,$:key=>controls[key],siteID:()=>current,cp:{path:()=>'',fileManagerURL:fileManagerURLFor('hosting'),api:()=>new Promise(resolve=>pending.push(resolve))},showSearchResults:result=>shown.push(result)});
  const first=search();current='site2';pending.shift()({entries:['wrong site']});await first;assert.equal(shown.length,0);
  const older=search();controls['#cpfmSearchInput'].value='two';const latest=search();
  pending[1]({entries:['latest']});await latest;pending[0]({entries:['stale']});await older;
  assert.equal(shown.length,1);assert.deepEqual(shown[0].entries,['latest']);
});

test('server explorer disables mutation actions even when selected',()=>{
  const fs=require('node:fs'),vm=require('node:vm');
  const source=fs.readFileSync(require('node:path').join(__dirname,'../web/file-manager.js'),'utf8');
  const code=source.slice(source.indexOf('  function syncSelection()'),source.indexOf('  function render(value)'))+';syncSelection';
  const actions=['upload-url','chmod','restore-items','edit','delete','download','view'].map(action=>({dataset:{fmAction:action},disabled:false}));
  const sandbox={page:{querySelector:()=>null,querySelectorAll:selector=>selector==='[data-fm-action]'?actions:[]},$:()=>({}),picked:()=>[{type:'file',size:1}],cp:{formatBytes:()=>''},siteID:()=>'server-explorer',listing:{trash:false},editableFile:()=>true,htmlFile:()=>false,extractableFile:()=>false,icon:()=>'',esc:value=>value,displayPath:()=>'',rows:()=>[],selected:new Set()};
  sandbox.cp.formatDateTime=()=>'';
  sandbox.kind=()=> 'File';
  vm.runInNewContext(code,sandbox)();
  assert.ok(actions.slice(0,5).every(action=>action.disabled));
  assert.ok(actions.slice(5).every(action=>!action.disabled));
});
