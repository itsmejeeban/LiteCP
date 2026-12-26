const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
test('both restore selectors default to the current website',()=>{
 const source=fs.readFileSync(require('node:path').join(__dirname,'../web/website-backups.js'),'utf8');
 const start=source.indexOf(' function review('),end=source.indexOf(' async function busyAction',start);
 const section={innerHTML:'',classList:{remove(){}}};
 const review=vm.runInNewContext(source.slice(start,end)+';review',{siteID:'selected',preview:null,esc:x=>String(x),cp:{state:()=>({sites:[{id:'other',domain:'other.test'},{id:'selected',domain:'selected.test'}],databases:[]}),formatBytes:()=>''},dialog:{querySelector:()=>section}});
 review({files:1,bytes:10,databases:[],roots:['home']});
 const selectors=Array.from(section.innerHTML.matchAll(/<select name="targetSiteID"[^>]*>(.*?)<\/select>/g),m=>m[1]);
 assert.equal(selectors.length,2);
 for(const options of selectors){assert.match(options,/<option value="selected" selected>/);assert.doesNotMatch(options,/<option value="other" selected>/);}
 review({files:1,bytes:10,databases:[],roots:['public_html'],hasPrivateFiles:true});
 assert.match(section.innerHTML,/Restore private files/);
 review({files:1,bytes:10,databases:[],roots:['public_html']});
 assert.doesNotMatch(section.innerHTML,/Restore private files/);
});

test('restored components are scoped to the signed-in role',()=>{
 const source=fs.readFileSync(require('node:path').join(__dirname,'../web/website-backups.js'),'utf8');
 const start=source.indexOf(' function review('),end=source.indexOf(' async function busyAction',start);
 const sample={files:1,bytes:1,databases:[],roots:['public_html','home'],websiteBackup:{operations:true,mail:true,dns:true,cron:true,warnings:['Temporary file vanished.']},mailboxes:['test@example.com'],dnsRecords:3,cronJobs:[{name:'<nightly>',schedule:'0 * * * *'}],builtInCron:{appType:'WordPress',enabled:true}};
 for(const role of ['hosting',undefined]){
  const section={innerHTML:'',classList:{remove(){}}};
  const review=vm.runInNewContext(source.slice(start,end)+';review',{siteID:'selected',preview:null,esc:x=>String(x).replaceAll('<','&lt;'),cp:{state:()=>({accessRole:role,sites:[{id:'selected',domain:'example.com'}],databases:[]}),formatBytes:String},dialog:{querySelector:()=>section}});
  review(sample);
  assert.match(section.innerHTML,/data-backup-component="home"/);
  assert.match(section.innerHTML,/data-backup-component="trash"/);
  assert.match(section.innerHTML,/Temporary file vanished/);
  for(const name of ['mail','dns','cron'])assert.equal(section.innerHTML.includes('data-backup-component="'+name+'"'),role===undefined);
  assert.equal(section.innerHTML.includes('test@example.com'),role===undefined);
  assert.equal(section.innerHTML.includes('3 DNS'),role===undefined);
  assert.equal(section.innerHTML.includes('&lt;nightly>'),role===undefined);
  assert.equal(section.innerHTML.includes('Built-in WordPress cron'),role===undefined);
  assert.doesNotMatch(section.innerHTML,/<nightly>/);
 }
});
