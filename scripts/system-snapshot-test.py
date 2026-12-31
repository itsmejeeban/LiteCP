import types, importlib.util, pathlib, tempfile, unittest, zipfile, json, hashlib, os
spec=importlib.util.spec_from_file_location('snapshot',pathlib.Path(__file__).with_name('system-snapshot.py'));s=importlib.util.module_from_spec(spec);spec.loader.exec_module(s)
class SnapshotTests(unittest.TestCase):
 def test_settings_keep_schedule_choice_without_replaying_remote_cleanup(self):
  settings = {'enabled':True,'scheduleStorage':'remote-only','pending':'old.zip','localCapture':'local.zip','pendingTarget':'old-id',
              'localRetention':2,'remoteRetention':7,
              'pendingRemoteOnly':True,'uploadStatus':'Uploading','destination':{'host':'backup.example'}}
  captured = json.loads(s.snapshot_settings(json.dumps(settings).encode()))
  self.assertEqual(captured, {'enabled':False,'scheduleStorage':'remote-only',
                              'localRetention':2,'remoteRetention':7,
                              'uploadStatus':'','destination':{'host':'backup.example'}})
  self.assertFalse(json.loads(s.snapshot_settings(b'{}'))['enabled'])

 def test_snapshot_history_roundtrip_without_pending_job(self):
  history=[{'name':'previous.zip','state':'complete','storage':'local'}]
  settings={'history':history,'localCapture':'current.zip','pendingTarget':'id','enabled':True}
  archive=s.BASE/'history.zip'
  with zipfile.ZipFile(archive,'w') as z:
   z.writestr('data/panel/snapshot-settings.json',s.snapshot_settings(json.dumps(settings).encode()))
  with zipfile.ZipFile(archive) as z:
   restored=json.loads(z.read('data/panel/snapshot-settings.json'))
  self.assertEqual(restored,{'history':history,'enabled':False,'uploadStatus':''})

 def test_restore_requires_php73_cli_and_fpm(self):
  from unittest.mock import patch
  sites=[{'phpVersion':'7.3'}]
  with patch.object(s.os,'access',side_effect=lambda path, mode:path=='/usr/local/bin/litecp-php73'), \
       patch.object(s.subprocess,'run',return_value=types.SimpleNamespace(returncode=1)) as check:
   with self.assertRaisesRegex(ValueError,'Install required PHP 7.3'):
    s.require_php_runtimes(sites)
   self.assertEqual(check.call_args.args[0],['systemctl','cat','litecp-php73-fpm'])
   check.return_value=types.SimpleNamespace(returncode=0)
   s.require_php_runtimes(sites)

 def test_failed_restore_cleans_staging(self):
  from unittest.mock import patch
  def reject(source, stage):
   (stage/'partially-extracted').write_text('fixture')
   raise ValueError('checksum mismatch')
  with patch.object(s,'inspect',side_effect=reject):
   with self.assertRaisesRegex(ValueError,'checksum mismatch'):
    s.restore(s.BASE/'invalid.zip','RESTORE ENTIRE LITECP')
  self.assertEqual(list(s.BASE.glob('restore-stage-*')),[])

 def test_memory_admission_does_not_change_normal_or_inspection(self):
  self.assertIsNone(s.acquire_memory_slot(False,'create','unused'))
  self.assertIsNone(s.acquire_memory_slot(True,'inspect','unused'))
 def test_memory_admission_holds_and_releases_descriptor(self):
  from unittest.mock import patch
  import sys
  calls=[]
  fake=types.SimpleNamespace(LOCK_EX=2,LOCK_NB=4,flock=lambda file,flags:calls.append(flags))
  with patch.dict(sys.modules,{'fcntl':fake}):
   slot=s.acquire_memory_slot(True,'create',str(self.root/'memory.lock'))
   self.assertFalse(slot.closed);self.assertEqual(calls,[6]);slot.close()
 def test_memory_busy_is_actionable_before_snapshot_service_changes(self):
  from unittest.mock import patch
  import sys
  def busy(*args):raise BlockingIOError()
  fake=types.SimpleNamespace(LOCK_EX=2,LOCK_NB=4,flock=busy)
  with patch.dict(sys.modules,{'fcntl':fake}):
   with self.assertRaisesRegex(RuntimeError,'one backup, restore, scan or application build'):
    s.acquire_memory_slot(True,'restore',str(self.root/'memory.lock'))

 def test_restore_remaps_dovecot_uid_to_destination(self):
  source='protocols = imap lmtp\nfirst_valid_uid = 991\n'
  self.assertEqual(s.remap_dovecot_vmail_uid(source,990),'protocols = imap lmtp\nfirst_valid_uid = 990\n')
  self.assertIn('first_valid_uid = 990',s.remap_dovecot_vmail_uid('protocols = imap lmtp',990))
  with self.assertRaises(ValueError):s.remap_dovecot_vmail_uid(source,0)
  with self.assertRaises(ValueError):s.remap_dovecot_vmail_uid(source+source,990)
 def setUp(self):
  self.tmp=tempfile.TemporaryDirectory();self.root=pathlib.Path(self.tmp.name);s.BASE=self.root/'snapshots';s.BASE.mkdir();s.ROOTS={'panel':str(self.root/'panel'),'websites':str(self.root/'websites')};s.EXCLUDE={};s.osinfo=lambda:('testos','1')
  self.original_generated=s.GENERATED_CONFIGS;s.GENERATED_CONFIGS=[str(self.root/'generated'/pathlib.Path(p).name) for p in self.original_generated]
  for p in s.ROOTS.values():pathlib.Path(p).mkdir()
  pathlib.Path(s.ROOTS['panel'],'config.json').write_text('{"admin":{"username":"qa","passwordHash":"pbkdf2-sha256$600000$00000000000000000000000000000000$0000000000000000000000000000000000000000000000000000000000000000"},"sites":[],"databases":[],"mailboxes":[]}');pathlib.Path(s.ROOTS['websites'],'index.php').write_text('<?php echo "snapshot";')
  s.config=lambda:json.loads(pathlib.Path(s.ROOTS['panel'],'config.json').read_text());s.managed_configs=lambda:[]
 def tearDown(self):s.GENERATED_CONFIGS=self.original_generated;self.tmp.cleanup()
 def test_argon2_administrator_snapshot_inspection(self):
  import base64
  encoded=lambda value:base64.b64encode(value).decode().rstrip('=')
  password='$argon2id$v=19$m=19456,t=2,p=1$'+encoded(bytes(16))+'$'+encoded(bytes(32))
  config_path=pathlib.Path(s.ROOTS['panel'],'config.json');cfg=json.loads(config_path.read_text());cfg['admin']['passwordHash']=password;config_path.write_text(json.dumps(cfg))
  path=s.BASE/'argon2.zip';s.create(path);self.assertEqual(s.inspect(path)['format'],'litecp-system-snapshot')
 def test_administrator_hash_format_bounds(self):
  import base64
  encoded=lambda value:base64.b64encode(value).decode().rstrip('=')
  valid='$argon2id$v=19$m=19456,t=2,p=1$'+encoded(bytes(16))+'$'+encoded(bytes(32))
  self.assertTrue(s.supported_admin_password_hash(valid))
  for value in [None,{},'',valid.replace('v=19','v=16'),valid.replace('m=19456','m=19455'),valid.replace('m=19456','m=65537'),valid.replace('m=19456','m=019456'),valid.replace('t=2','t=6'),valid.replace('p=1','p=0'),valid.replace('p=1','p=5'),valid+'=',valid[:-1]+'B',valid.replace(encoded(bytes(16)),encoded(bytes(15)),1)]:
   with self.subTest(value=value):self.assertFalse(s.supported_admin_password_hash(value))
  legacy='pbkdf2-sha256$600000$'+'0'*32+'$'+'0'*64
  self.assertTrue(s.supported_admin_password_hash(legacy))
  self.assertFalse(s.supported_admin_password_hash(legacy.replace('600000','99999')))
  self.assertFalse(s.supported_admin_password_hash(legacy.replace('600000','2000001')))
 def test_missing_service_accounts_are_checked_before_replacement(self):
  from unittest.mock import patch
  path=s.BASE/'preflight.zip';s.create(path)
  with patch.object(s,'validate_restore_accounts',side_effect=ValueError('Install required service account opendkim')),patch.object(s,'config',side_effect=AssertionError('destination processing must not start')):
   with self.assertRaisesRegex(ValueError,'required service account opendkim'):s.restore(path,'RESTORE ENTIRE LITECP')
  self.assertEqual(pathlib.Path(s.ROOTS['websites'],'index.php').read_text(),'<?php echo "snapshot";')
 def test_optional_account_requirement_follows_snapshot_contents(self):
  from unittest.mock import patch
  stage=self.root/'preflight';(stage/'data/mail-config/dkim').mkdir(parents=True)
  with patch('pwd.getpwnam',side_effect=KeyError):
   with self.assertRaisesRegex(ValueError,'required service account opendkim'):s.validate_restore_accounts(stage)
  with patch('pwd.getpwnam') as lookup:s.validate_restore_accounts(stage);lookup.assert_called_once_with('opendkim')
 def test_mysql_preflight_rejects_unmanaged_collisions_and_root(self):
  from unittest.mock import patch
  cfg={'databases':[{'name':'qa_import','username':'qa_user'}]}
  with patch.object(s,'mysql_existing',return_value=['qa_import']):
   with self.assertRaisesRegex(ValueError,'unmanaged MySQL'):s.preflight_mysql_replacement(cfg,{})
  with self.assertRaisesRegex(ValueError,'database user'):s.mysql_managed_objects({'databases':[{'name':'qa_import','username':'root'}]})
  with self.assertRaisesRegex(ValueError,'managed database'):s.mysql_managed_objects({'databases':[{'name':'mysql','username':'qa_user'}]})
 def test_mysql_rollback_retains_failed_data_before_drop(self):
  from unittest.mock import patch
  source={'databases':[{'name':'qa_import','username':'qa_user'}]};rollback=self.root/'sql-recovery';rollback.mkdir();recovery=self.root/'mysql-recovery.zip'
  with zipfile.ZipFile(recovery,'x') as archive:
   archive.writestr('mysql/users.sql','-- original users');archive.writestr('mysql/databases.sql','-- original databases')
  commands=[]
  def command(args,**kw):
   query=kw.get('input',b'').decode();commands.append(query)
   if query.startswith('SHOW CREATE USER'):return b"CREATE USER 'qa_user'@'localhost' IDENTIFIED BY 'fixture';\nGRANT USAGE ON *.* TO 'qa_user'@'localhost'\n"
   if query.startswith('DROP '):
    self.assertEqual((rollback/'failed-restored-databases.sql').read_bytes(),b'-- failed database retained')
    self.assertIn('CREATE USER',(rollback/'failed-restored-users.sql').read_text())
   return b''
  def dump(args,**kw):kw['stdout'].write(b'-- failed database retained');kw['stdout'].flush();return types.SimpleNamespace(returncode=0)
  with patch.object(s,'mysql_existing',side_effect=lambda kind,names:['qa_import'] if kind=='databases' else ['qa_user']),patch.object(s,'run',side_effect=command),patch.object(s.subprocess,'run',side_effect=dump):s.rollback_mysql(source,{},recovery,rollback)
  self.assertIn('DROP DATABASE IF EXISTS `qa_import`;',commands)
  self.assertIn("DROP USER IF EXISTS 'qa_user'@'localhost';",commands)
  self.assertEqual(commands[-2:],['-- original users','-- original databases'])
 def test_failed_sql_backup_prevents_rollback_drop(self):
  from unittest.mock import patch
  with patch.object(s,'mysql_existing',return_value=['qa_import']),patch.object(s.subprocess,'run',side_effect=RuntimeError('backup failed')),patch.object(s,'run') as command:
   with self.assertRaisesRegex(RuntimeError,'backup failed'):s.rollback_mysql({'databases':[{'name':'qa_import','username':'qa_user'}]},{},self.root/'none.zip',self.root)
  command.assert_not_called()
 def test_restore_preserves_optional_destination_configuration_missing_from_source(self):
  from unittest.mock import patch
  path=s.BASE/'old-source.zip';s.create(path)
  optional=self.root/'optional-signer.conf';optional.write_text('destination signer config')
  with patch.object(s,'SERVICE_CONFIGS',[str(optional)]),patch.object(s,'managed_configs',return_value=[str(optional)]),patch.object(s,'run',return_value=b''),patch.object(s.subprocess,'run',return_value=types.SimpleNamespace(returncode=1,stdout=b'')),patch.object(s,'php_units',return_value=[]),patch.object(s,'pause_containers',return_value=[]):
   self.assertTrue(s.restore(path,'RESTORE ENTIRE LITECP')['restored'])
  self.assertEqual(optional.read_text(),'destination signer config')
 def test_live_creation_does_not_stop_services_or_containers(self):
  from unittest.mock import patch
  import sys
  path=s.BASE/'live.zip'
  result={'path':str(path),'size':1}
  lock=types.SimpleNamespace(LOCK_EX=2,LOCK_NB=4,flock=lambda file,flags:None)
  with patch.dict(sys.modules,{'fcntl':lock}),patch.object(s.os,'geteuid',return_value=0,create=True),\
       patch.object(sys,'argv',['snapshot.py','create',str(path)]),patch.object(s,'create',return_value=result) as create,\
       patch.object(s.subprocess,'run') as command,patch.object(s,'pause_containers') as pause,patch.object(s,'resume_containers') as resume:
   s.main()
  create.assert_called_once_with(path)
  command.assert_not_called()
  pause.assert_not_called()
  resume.assert_not_called()
  self.assertEqual(json.loads((s.BASE/'status.json').read_text())['state'],'complete')
 def test_live_mysql_dump_skips_table_locks_and_gtid_export(self):
  from unittest.mock import patch
  for version in ('8.4.13','10.11.14-MariaDB'):
   with self.subTest(version=version),patch.object(s,'run',return_value=b'') as query,patch.object(s.subprocess,'run') as mysql:
    s.dump_snapshot_databases(self.root/'db.sql',['site_db'],version,True)
    self.assertIn('information_schema.TABLES',query.call_args.args[0][-1])
    args=mysql.call_args.args[0]
    self.assertIn('--single-transaction',args)
    self.assertIn('--skip-lock-tables',args)
    self.assertEqual('--set-gtid-purged=OFF' in args,'MariaDB' not in version)
 def test_live_mysql_dump_rejects_non_transactional_tables(self):
  from unittest.mock import patch
  with patch.object(s,'run',return_value=b'site_db\tlegacy\tMyISAM\n'),patch.object(s.subprocess,'run') as command:
   with self.assertRaisesRegex(ValueError,'site_db.legacy uses MyISAM'):
    s.dump_snapshot_databases(self.root/'db.sql',['site_db'],'8.4.13',True)
  command.assert_not_called()
 def test_live_file_is_retried_and_manifest_matches_captured_bytes(self):
  from unittest.mock import patch
  source=self.root/'active.txt';source.write_bytes(b'old data')
  archive_path=self.root/'capture.zip'
  fstat=os.fstat
  calls=0
  def changing_source(fd):
   nonlocal calls
   calls+=1
   if calls==2:source.write_bytes(b'new file data')
   return fstat(fd)
  with zipfile.ZipFile(archive_path,'w') as archive,patch.object(s.os,'fstat',side_effect=changing_source):
   metadata=s.capture_file(archive,'active.txt',source,self.root)
  with zipfile.ZipFile(archive_path) as archive:
   self.assertEqual(archive.namelist(),['active.txt'])
   self.assertEqual(archive.read('active.txt'),b'new file data')
  self.assertEqual(metadata['sha256'],hashlib.sha256(b'new file data').hexdigest())
  self.assertEqual(metadata['size'],len(b'new file data'))
 def test_roundcube_backup_captures_committed_wal_while_source_is_open(self):
  import contextlib, sqlite3, sys
  source=self.root/'webmail.db'
  with contextlib.closing(sqlite3.connect(str(source))) as database:
   database.execute('PRAGMA journal_mode=WAL')
   database.execute('CREATE TABLE contacts (name TEXT)')
   database.execute("INSERT INTO contacts VALUES ('Example')")
   database.commit()
   self.assertTrue(pathlib.Path(str(source)+'-wal').exists())
   copy=self.root/'mail-backup.db'
   s.run([sys.executable,'-I','-c',s.SQLITE_ONLINE_BACKUP,str(source),str(copy)])
   with contextlib.closing(sqlite3.connect(str(copy))) as backup:
    self.assertEqual(backup.execute('SELECT name FROM contacts').fetchone(),('Example',))
   helper={'__name__':'roundcube_snapshot_test'}
   exec(s.SQLITE_ONLINE_BACKUP,helper)
   legacy=types.SimpleNamespace(execute=database.execute,iterdump=database.iterdump)
   with contextlib.closing(sqlite3.connect(':memory:')) as backup:
    helper['copy_database'](legacy,backup)
    self.assertEqual(backup.execute('SELECT name FROM contacts').fetchone(),('Example',))
 def test_partial_pause_retains_recovery_list(self):
  original=s.run;original_which=s.shutil.which;ids=[]
  try:
   s.shutil.which=lambda _:True
   def command(args,**kw):
    if args[1]=='ps':return b'first litecp-app-one\nsecond litecp-app-two\n'
    if args[1]=='stop' and args[-1]=='second':raise RuntimeError('stop failed')
    if args[1]=='inspect':return b'running'
    return b''
   s.run=command
   with self.assertRaises(RuntimeError):s.pause_containers(ids)
   self.assertEqual(ids,['first','second'])
  finally:s.run=original;s.shutil.which=original_which
 def test_stop_error_after_exit_is_verified(self):
  original=s.run;original_which=s.shutil.which
  try:
   s.shutil.which=lambda _:True
   def command(args,**kw):
    if args[1]=='ps':return b'first litecp-app-one\n'
    if args[1]=='stop':raise RuntimeError('conmon exited')
    return b'exited'
   s.run=command;self.assertEqual(s.pause_containers(),['first'])
   self.assertEqual(s.resume_containers(['first']),['first'])
  finally:s.run=original;s.shutil.which=original_which
 def test_round_trip_checksums_modes_and_stage(self):
  path=s.BASE/'test.zip';s.create(path);stage=self.root/'stage';stage.mkdir();m=s.inspect(path,stage);self.assertEqual(m['format'],'litecp-system-snapshot');self.assertEqual((stage/'data/websites/index.php').read_text(),'<?php echo "snapshot";')
 def test_completed_snapshot_cannot_overwrite_an_existing_archive(self):
  path=s.BASE/'existing.zip';path.write_bytes(b'keep existing backup')
  with self.assertRaises(FileExistsError):s.create(path)
  self.assertEqual(path.read_bytes(),b'keep existing backup')
 def test_live_quota_image_is_not_captured(self):
  pathlib.Path(s.ROOTS['panel'],'website-storage.ext4').write_bytes(b'live filesystem image')
  path=s.BASE/'quota.zip';s.create(path);s.inspect(path)
  with zipfile.ZipFile(path) as z:
   self.assertNotIn('data/panel/website-storage.ext4',z.namelist())
   self.assertIn('data/websites/index.php',z.namelist())
 def test_legacy_snapshot_cannot_replace_live_quota_image(self):
  path=s.BASE/'original.zip';s.create(path);other=s.BASE/'legacy.zip';name='data/panel/website-storage.ext4';data=b'live filesystem image'
  with zipfile.ZipFile(path) as source,zipfile.ZipFile(other,'w') as dest:
   for item in source.infolist():
    content=source.read(item)
    if item.filename=='manifest.json':
     m=json.loads(content);m['files'][name]={'mode':0o600,'uid':0,'gid':0,'size':len(data),'sha256':hashlib.sha256(data).hexdigest()};content=json.dumps(m).encode()
    dest.writestr(item,content)
   dest.writestr(name,data)
  with self.assertRaisesRegex(ValueError,'Invalid data location'):s.inspect(other)
 def test_snapshot_settings_do_not_replay_source_upload(self):
  settings=pathlib.Path(s.ROOTS['panel'],'snapshot-settings.json');settings.write_text(json.dumps({'enabled':True,'scheduleStorage':'remote-only','pendingRemoteOnly':True,'pending':'old.zip','localCapture':'local.zip','pendingTarget':'old-id','uploadStatus':'Uploading','destination':{'host':'backup.example'}}),encoding='utf-8')
  path=s.BASE/'test.zip';s.create(path);s.inspect(path)
  with zipfile.ZipFile(path) as z:captured=json.loads(z.read('data/panel/snapshot-settings.json'))
  self.assertFalse(captured['enabled']);self.assertNotIn('pending',captured);self.assertEqual(captured['destination']['host'],'backup.example')
  self.assertNotIn('localCapture',captured);self.assertNotIn('pendingTarget',captured)
  self.assertNotIn('pendingRemoteOnly',captured);self.assertEqual(captured['scheduleStorage'],'remote-only')
  self.assertTrue(json.loads(settings.read_text())['enabled'])
 def test_rejects_corrupt_and_unlisted_members(self):
  path=s.BASE/'test.zip';s.create(path)
  with zipfile.ZipFile(path,'a') as z:z.writestr('../../escape','bad')
  with self.assertRaises(ValueError):s.inspect(path)
 def test_rejects_external_symlink(self):
  pathlib.Path(s.ROOTS['websites'],'escape').symlink_to('/etc/shadow')
  path=s.BASE/'test.zip'
  with self.assertRaises(ValueError):s.create(path)
  self.assertFalse(path.exists())
 def test_snapshot_omits_in_progress_hosting_uploads(self):
  site = pathlib.Path(s.ROOTS['websites'], 'example.com')
  staging = site/'.litecp-write-abcdef1234567890'
  staging.mkdir(parents=True)
  (staging/'upload-part').write_text('unfinished')
  (site/'private.env').write_text('include this')
  path = s.BASE/'no-upload-staging.zip'
  s.create(path)
  with zipfile.ZipFile(path) as archive:
   self.assertIn('data/websites/example.com/private.env', archive.namelist())
   self.assertFalse(any(staging.name in name for name in archive.namelist()))
  self.assertTrue((staging/'upload-part').exists())
 def test_snapshot_omits_installer_recovery_and_preserves_local_symlinks(self):
  backups = self.root/'backups'
  s.ROOTS['backups'] = str(backups)
  recovery = backups/'feature-install-20261118T142621Z'
  private = recovery/'etc'/'dovecot'/'private'
  private.mkdir(parents=True)
  outside = self.root/'outside-certificate.pem'
  outside.write_text('external certificate fixture')
  symlink = private/'dovecot.pem'
  symlink.symlink_to('../../../../../outside-certificate.pem')
  (recovery/'recovery-note').write_text('installer recovery data')
  (backups/'feature-install-manual').write_text('an ordinary backup with a similar name')
  path = s.BASE/'without-installer-recovery.zip'
  s.create(path)
  manifest = s.inspect(path)
  with zipfile.ZipFile(path) as archive:
   self.assertIn('data/backups/feature-install-manual', archive.namelist())
   self.assertIn('data/websites/index.php', archive.namelist())
   self.assertFalse(any('/'+recovery.name in name for name in archive.namelist()))
  self.assertFalse(any('/'+recovery.name in name for name in manifest['files']))
  self.assertEqual((recovery/'recovery-note').read_text(), 'installer recovery data')
  self.assertEqual(os.readlink(symlink), '../../../../../outside-certificate.pem')
  self.assertEqual(symlink.read_text(), 'external certificate fixture')
  other = backups/'feature-install-manual-link'
  other.symlink_to('../outside-certificate.pem')
  with self.assertRaisesRegex(ValueError, 'External symlink'):
   s.create(s.BASE/'unsafe-backup.zip')

 def test_restore_preserves_installer_recovery_and_accepts_older_archives(self):
  from unittest.mock import patch
  backups = self.root/'backups'
  s.ROOTS['backups'] = str(backups)
  collision = backups/'feature-install-20261118T142621Z'
  source_only = backups/'feature-install-20261119T142621Z'
  collision.mkdir(parents=True)
  source_only.mkdir()
  (collision/'source-note').write_text('source recovery data')
  (source_only/'source-note').write_text('another recovery folder from the old ZIP')
  (backups/'ordinary-backup').write_text('captured website backup')
  path = s.BASE/'legacy.zip'
  with patch.object(s, 'installer_recovery_folder', return_value=False):
   s.create(path)
  self.assertIn('data/backups/'+collision.name+'/source-note', s.inspect(path)['files'])
  source_only.rename(self.root/'source-only-fixture')
  (collision/'source-note').rename(collision/'local-note')
  (collision/'local-note').write_text('destination recovery data')
  (self.root/'local-cert.pem').write_text('destination certificate')
  symlink = collision/'dovecot.pem'
  symlink.symlink_to('../../local-cert.pem')
  (backups/'ordinary-backup').write_text('destination website backup')
  move = s.shutil.move
  def preserve_local_recovery(source, destination, *args, **kwargs):
   self.assertNotEqual(pathlib.Path(source), collision, 'restore must keep installer recovery in place')
   return move(source, destination, *args, **kwargs)
  with patch.object(s.shutil, 'move', side_effect=preserve_local_recovery), \
       patch.object(s, 'run', return_value=b''), patch.object(s.subprocess, 'run', return_value=types.SimpleNamespace(returncode=1)), \
       patch.object(s, 'php_units', return_value=[]), patch.object(s, 'pause_containers', return_value=[]):
   self.assertTrue(s.restore(path, 'RESTORE ENTIRE LITECP')['restored'])
  self.assertEqual((collision/'local-note').read_text(), 'destination recovery data')
  self.assertFalse((collision/'source-note').exists())
  self.assertEqual(os.readlink(symlink), '../../local-cert.pem')
  self.assertEqual(symlink.read_text(), 'destination certificate')
  self.assertEqual((source_only/'source-note').read_text(), 'another recovery folder from the old ZIP')
  self.assertEqual((backups/'ordinary-backup').read_text(), 'captured website backup')
  with zipfile.ZipFile(path) as archive:
   self.assertEqual(archive.read('data/backups/'+collision.name+'/source-note'), b'source recovery data')

 def test_rejects_os_mismatch(self):
  path=s.BASE/'test.zip';s.create(path);s.osinfo=lambda:('other','1')
  with self.assertRaises(ValueError):s.inspect(path)
 def test_restore_replaces_only_fixture_and_retains_recovery(self):
  path=s.BASE/'test.zip';s.create(path);pathlib.Path(s.ROOTS['websites'],'index.php').write_text('destination old data')
  original_run=s.run;original_sub=s.subprocess.run;original_php=s.php_units;original_pause=s.pause_containers
  try:
   s.run=lambda *a,**kw:b'';s.subprocess.run=lambda *a,**kw:types.SimpleNamespace(returncode=1,stdout=b'');s.php_units=lambda:[];s.pause_containers=lambda ids=None:[]
   result=s.restore(path,'RESTORE ENTIRE LITECP')
   self.assertTrue(result['restored']);self.assertEqual(pathlib.Path(s.ROOTS['websites'],'index.php').read_text(),'<?php echo "snapshot";');self.assertTrue(pathlib.Path(result['recovery']).exists())
  finally:s.run=original_run;s.subprocess.run=original_sub;s.php_units=original_php;s.pause_containers=original_pause
 def test_restore_failure_recovers_fixture_files(self):
  path=s.BASE/'test.zip';s.create(path);pathlib.Path(s.ROOTS['websites'],'index.php').write_text('destination old data')
  original_run=s.run;original_sub=s.subprocess.run;original_php=s.php_units;original_pause=s.pause_containers
  try:
   def command(args,**kw):
    if args==['nginx','-t']:raise RuntimeError('test failure')
    return b''
   s.run=command;s.subprocess.run=lambda *a,**kw:types.SimpleNamespace(returncode=1,stdout=b'');s.php_units=lambda:[];s.pause_containers=lambda ids=None:[]
   with self.assertRaises(RuntimeError):s.restore(path,'RESTORE ENTIRE LITECP')
   self.assertEqual(pathlib.Path(s.ROOTS['websites'],'index.php').read_text(),'destination old data')
  finally:s.run=original_run;s.subprocess.run=original_sub;s.php_units=original_php;s.pause_containers=original_pause
 def test_requires_exact_restore_confirmation(self):
  with self.assertRaises(ValueError):s.restore(s.BASE/'none.zip','yes')
 def test_mounted_website_root_is_preserved_on_restore_and_rollback(self):
  from unittest.mock import patch
  for fail in (False,True):
   with self.subTest(rollback=fail):
    website=pathlib.Path(s.ROOTS['websites']);marker=website/'index.php'
    config_path=pathlib.Path(s.ROOTS['panel'],'config.json');cfg=json.loads(config_path.read_text());cfg['settings']={'emailHostingEnabled':True};cfg['mailDomains']=[{'domain':'audit.example'}];config_path.write_text(json.dumps(cfg))
    marker.write_text('snapshot content');path=s.BASE/('mount-'+str(fail)+'.zip');s.create(path)
    marker.write_text('destination content');inode=website.stat().st_ino
    original_move=s.shutil.move
    def move(source,destination,*args,**kwargs):
     self.assertNotEqual(pathlib.Path(source),website,'must not move the mount point')
     return original_move(source,destination,*args,**kwargs)
    commands=[]
    def command(args,**kwargs):
     commands.append(args)
     if fail and args==['nginx','-t']:raise RuntimeError('mounted rollback test')
     return b''
    service_calls=[]
    def subprocess_run(args,**kwargs):
     service_calls.append(args)
     return types.SimpleNamespace(returncode=0 if args==['selinuxenabled'] or args[:2]==['systemctl','start'] else 1,stdout=b'')
    with patch.object(s.zipfile,'ZipFile',wraps=s.zipfile.ZipFile) as archives,patch.object(s.os.path,'ismount',side_effect=lambda p:pathlib.Path(p)==website),patch.object(s.shutil,'move',side_effect=move),patch.object(s.shutil,'which',return_value='/usr/sbin/selinuxenabled'),patch.object(s,'run',side_effect=command),patch.object(s.subprocess,'run',side_effect=subprocess_run),patch.object(s,'php_units',return_value=[]),patch.object(s,'pause_containers',return_value=[]):
     if fail:
      with self.assertRaisesRegex(RuntimeError,'mounted rollback test'):s.restore(path,'RESTORE ENTIRE LITECP')
     else:self.assertTrue(s.restore(path,'RESTORE ENTIRE LITECP')['restored'])
     self.assertLessEqual(archives.call_count,4,'archive directory must not be reopened for each restored file')
    self.assertNotIn(['systemctl','start','opendkim'],service_calls,'do not start an optional signer that is not installed')
    self.assertEqual(website.stat().st_ino,inode)
    relabel=next(i for i,args in enumerate(commands) if args[0]=='restorecon')
    self.assertLess(relabel,commands.index(['systemd-run','--scope','--quiet','/usr/local/bin/litecp','snapshot-reconcile']))
    self.assertEqual(marker.read_text(),'destination content' if fail else 'snapshot content')
 def test_rejects_configuration_manifest_injection(self):
  path=s.BASE/'test.zip';s.create(path);other=s.BASE/'bad.zip'
  with zipfile.ZipFile(path) as source,zipfile.ZipFile(other,'w') as dest:
   for f in source.infolist():
    data=source.read(f)
    if f.filename=='manifest.json':m=json.loads(data);m['configs']=['/etc/shadow'];data=json.dumps(m).encode()
    dest.writestr(f,data)
  with self.assertRaises(ValueError):s.inspect(other)
if __name__=='__main__':unittest.main()
