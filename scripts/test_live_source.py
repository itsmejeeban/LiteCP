import importlib.util
import io
import os
import tarfile
import tempfile
import json
import pathlib
import stat
import sys
import unittest
import types
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('live_source',pathlib.Path(__file__).with_name('live-source.py'))
source = importlib.util.module_from_spec(spec)
spec.loader.exec_module(source)

class LiveSourceTests(unittest.TestCase):
    def test_cpanel_supplements_only_missing_account_databases(self):
        inventory = {'result': {'status': 1, 'data': [
            {'database': 'already_exported'}, {'database': 'site_wordpress'},
            {'database': '../unsafe'},
        ]}}

        def dump(args, stdout, stderr, **kwargs):
            self.assertEqual(args[-1], 'site_wordpress')
            if '--no-tablespaces' in args:
                stdout.write(b'incomplete dump')
                stderr.write(b"unknown option '--no-tablespaces'")
                return types.SimpleNamespace(returncode=2)
            stdout.write(b'CREATE TABLE fixture(id INT);')
            return types.SimpleNamespace(returncode=0)

        warnings = []
        with tempfile.TemporaryDirectory() as directory, \
                patch.object(source, 'command', return_value=json.dumps(inventory)), \
                patch.object(source.shutil, 'which', return_value='/usr/bin/mysqldump'), \
                patch.object(source.subprocess, 'run', side_effect=dump) as run, \
                patch.object(source.tempfile, 'TemporaryFile', side_effect=lambda **kwargs: io.BytesIO()):
            root = pathlib.Path(directory)
            native, portable = root / 'native.tar.gz', root / 'portable.tar.gz'
            with tarfile.open(native, 'w:gz') as archive:
                for name, data in [('already_exported.SQL', b'SELECT 1;'), ('site_wordpress.sql', b'')]:
                    entry = tarfile.TarInfo('cpmove-site/mysql/' + name)
                    entry.size = len(data)
                    archive.addfile(entry, io.BytesIO(data))
            source.cpanel_portable(native, portable, supplement=lambda target, included:
                source.supplement_cpanel_databases(target, included, 'site', root, None, warnings))
            self.assertEqual(run.call_count, 2)
            with tarfile.open(portable) as archive:
                self.assertEqual(archive.getnames(), ['mysql/already_exported.sql', 'mysql/site_wordpress.sql', 'cpanel_account/format.json'])
                self.assertEqual(archive.extractfile('mysql/already_exported.sql').read(), b'SELECT 1;')
                self.assertEqual(archive.extractfile('mysql/site_wordpress.sql').read(), b'CREATE TABLE fixture(id INT);')

    def test_plesk_subdomain_capture_uses_subscription_and_selected_root(self):
        def query(args, log=None):
            if args[1:]==['bin','site','--list']:
                return 'example.test\napi.example.test\n'
            if args[1:3]==['bin','pleskbackup']:
                return ''
            if 'hosting.www_root,sys_users.home' in args[-1]:
                return 'api.example.test\towner\t/var/www/vhosts/example.test/api\t/var/www/vhosts/example.test\n'
            self.fail('Unexpected Plesk command: '+repr(args))
        with patch.object(source.os,'geteuid',return_value=0,create=True), patch.object(source.shutil,'which',return_value='/usr/sbin/plesk'), patch.object(source,'command',side_effect=query) as command, patch.object(source,'plesk_backup_subscription',return_value='example.test'), patch.object(source,'plesk_website_databases',return_value=['api_db']) as databases, patch.object(source,'laravel_private_files',return_value=(None, [])), patch.object(source.pathlib.Path,'mkdir'), patch.object(source.pathlib.Path,'is_file',return_value=True), patch.object(source.pathlib.Path,'is_dir',return_value=True), patch.object(source.pathlib.Path,'is_absolute',return_value=True), patch.object(source.pathlib.Path,'is_symlink',return_value=False), patch('builtins.open',unittest.mock.mock_open()), patch.object(source.os,'chmod'), patch.object(source,'describe',return_value={'path':'fixture'}), patch.object(source.tarfile,'open') as archive, patch.object(source.subprocess,'run',return_value=types.SimpleNamespace(returncode=0)) as dump:
            result=source.export({'platform':'plesk','mode':'capture','account':'api.example.test','job':'abcdefghijklmnop'})
            backup=next(call.args[0] for call in command.call_args_list if call.args[0][1:3]==['bin','pleskbackup'])
            self.assertEqual(backup[3:5],['--domains-name','example.test'])
            self.assertIn('-keep-local-backup',backup)
            self.assertEqual(databases.call_args.args[1:3],('api.example.test','example.test'))
            self.assertEqual(databases.call_args.args[3],pathlib.Path('/var/www/vhosts/example.test/api'))
            self.assertEqual(dump.call_args.args[0][:4],['/usr/sbin/plesk','db','dump','api_db'])
            added=archive.return_value.__enter__.return_value.add.call_args_list
            self.assertEqual(added[0].args[0],pathlib.Path('/var/www/vhosts/example.test/api'))
            self.assertEqual([call.kwargs['arcname'] for call in added],['httpdocs','databases/api_db.sql'])
            self.assertIsNotNone(result['native'])
            self.assertIsNotNone(result['portable'])

    def test_laravel_private_files_keep_document_root_layout(self):
        for layout in ('sibling', 'sibling-bootstrap', 'standard', 'flattened'):
            with self.subTest(layout=layout), tempfile.TemporaryDirectory() as directory:
                home = pathlib.Path(directory).resolve()
                app = home if layout == 'flattened' else home / 'client-app'
                public = home / 'public_html' if layout.startswith('sibling') else app / 'public'
                public.mkdir(parents=True)
                include_base = '/../client-app/' if layout.startswith('sibling') else '/../'
                bootstrap = 'bootstrap/app.php' if layout == 'sibling-bootstrap' else include_base + 'bootstrap/app.php'
                (public / 'index.php').write_text(
                    "<?php require __DIR__ . '" + include_base + "vendor/autoload.php'; "
                    "require_once '" + bootstrap + "';")
                for name in ('vendor/autoload.php', 'bootstrap/app.php', 'app/Job.php', '.env', '.ssh/key'):
                    path = app / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text('fixture')
                (home / 'unrelated-site').mkdir()
                found, selected = source.laravel_private_files(public, home)
                self.assertEqual(found, app)
                names = {name for _, name in selected}
                if layout.startswith('sibling'):
                    self.assertEqual(names, {'private_home/client-app'})
                else:
                    self.assertEqual(names, {'private_home/.env','private_home/app','private_home/bootstrap','private_home/vendor'})

    def test_laravel_private_files_reject_external_application(self):
        with tempfile.TemporaryDirectory() as directory:
            home = pathlib.Path(directory).resolve()
            tenant = home / 'site'
            tenant.mkdir()
            (tenant / 'index.php').write_text(
                "<?php require '../other-site/vendor/autoload.php'; require '../other-site/bootstrap/app.php';")
            with self.assertRaisesRegex(RuntimeError, 'outside the selected website home'):
                source.laravel_private_files(tenant, tenant)

    def test_laravel_private_files_reject_other_website_in_project(self):
        with tempfile.TemporaryDirectory() as directory:
            project = pathlib.Path(directory).resolve() / 'app'
            related = [(project, 'private_home/app')]
            source.check_laravel_scope(related, [str(project.parent / 'other-site' / 'public')])
            with self.assertRaisesRegex(RuntimeError, 'overlaps another website document root'):
                source.check_laravel_scope(related, [str(project / 'other-site' / 'public')])

    @unittest.skipUnless(os.name == 'posix', 'uses Linux directory descriptors')
    def test_laravel_private_archive_preserves_bytes_without_host_secrets(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory).resolve()
            project = root / 'app'
            project.mkdir()
            (project / '.env').write_bytes(b'APP_KEY=private')
            (project / '.ssh').mkdir()
            (project / '.ssh' / 'id_rsa').write_bytes(b'account secret')
            outside = root / 'outside'
            outside.write_bytes(b'unrelated secret')
            (project / 'symbolic-link').symlink_to(outside)
            os.link(outside, project / 'hard-link')
            archive = io.BytesIO()
            skipped = []
            with tarfile.open(fileobj=archive, mode='w:gz') as target:
                source.add_laravel_private_files(target, [(project, 'private_home/app')], skipped)
            archive.seek(0)
            with tarfile.open(fileobj=archive) as target:
                self.assertEqual(target.getnames(), ['private_home/app', 'private_home/app/.env'])
                self.assertEqual(target.extractfile('private_home/app/.env').read(), b'APP_KEY=private')
            self.assertEqual(len(skipped), 3)

    def test_plesk_private_env_selects_only_subscription_database(self):
        inventory = 'related_db\texample.test\nunrelated_db\texample.test\n'
        with tempfile.TemporaryDirectory() as directory, patch.object(source, 'command', return_value=inventory):
            root = pathlib.Path(directory)
            private = root / '.env'
            private.write_text('DB_DATABASE=related_db\nAPP_KEY=private\n')
            self.assertEqual(source.plesk_website_databases('/usr/sbin/plesk','api.example.test','example.test',root/'public',private), ['related_db'])
            private.write_text('DB_DATABASE=global_db\n')
            self.assertEqual(source.plesk_website_databases('/usr/sbin/plesk','api.example.test','example.test',root/'public',private), [])

    def test_cpanel_private_directory_names_are_not_account_metadata(self):
        with tempfile.TemporaryDirectory() as directory:
            archive=pathlib.Path(directory)/'native.tar.gz'
            portable=pathlib.Path(directory)/'portable.tar.gz'
            names=['cpmove-user/homedir/public_html/index.php','cpmove-user/homedir/app/public_html/index.php','cpmove-user/homedir/app/mysql/schema.sql','cpmove-user/mysql/user_db.sql','cpmove-user/other/public_html/injected.php']
            with tarfile.open(archive,'w:gz') as target:
                for name in names:
                    info=tarfile.TarInfo(name);info.size=4;target.addfile(info,io.BytesIO(b'test'))
            self.assertEqual(source.cpanel_portable(archive,portable),(1,2,0,False))
            with tarfile.open(portable) as result:
                self.assertEqual(result.getnames(),['public_html/index.php','private_home/app/public_html/index.php','private_home/app/mysql/schema.sql','mysql/user_db.sql','cpanel_account/format.json'])

    def test_cpanel_preserves_explicit_nested_public_document_root(self):
        for rule, expected_root in [
            (b'RewriteEngine On\nRewriteCond %{REQUEST_URI} !^/public/\nRewriteRule ^(.*)$ public/$1 [L]\n', 'public_html'),
            (b'RewriteEngine On\n# RewriteRule ^(.*)$ public/$1 [L]\n', 'public_html/public'),
            (b'RewriteEngine Off\nRewriteRule ^(.*)$ public/$1 [L]\n', 'public_html/public'),
        ]:
            with self.subTest(rule=rule), tempfile.TemporaryDirectory() as directory:
                native = pathlib.Path(directory) / 'native.tar.gz'
                portable = pathlib.Path(directory) / 'portable.tar.gz'
                index = b"<?php require dirname(__DIR__) . '/app/bootstrap.php';"
                files = {
                    '.htaccess': rule,
                    'index.php': b'legacy entry point',
                    'public/index.php': index,
                    'public/assets/app.css': b'.auth-logo { width: 64px; }',
                    'public/assets/app.js': b'void 0;',
                    'app/bootstrap.php': b'<?php',
                    'database/schema.sql': b'CREATE TABLE fixture(id INT);',
                    '.env': b'DB_DATABASE=fixture',
                }
                with tarfile.open(native, 'w:gz') as target:
                    for name, data in files.items():
                        entry = tarfile.TarInfo('cpmove-user/homedir/public_html/' + name)
                        entry.size = len(data)
                        target.addfile(entry, io.BytesIO(data))
                source.cpanel_portable(native, portable)
                with tarfile.open(portable) as result:
                    self.assertEqual(result.extractfile(expected_root + '/index.php').read(), index)
                    self.assertEqual(result.extractfile(expected_root + '/assets/app.css').read(), files['public/assets/app.css'])
                    self.assertEqual(result.extractfile(expected_root + '/assets/app.js').read(), files['public/assets/app.js'])
                    if expected_root == 'public_html':
                        for name in ('index.php', 'app/bootstrap.php', 'database/schema.sql', '.env', '.htaccess'):
                            self.assertEqual(result.extractfile('private_home/' + name).read(), files[name])
                        self.assertNotIn('public_html/app/bootstrap.php', result.getnames())
                        self.assertNotIn('public_html/public/index.php', result.getnames())

    def test_litecp_urlsafe_identifier_reaches_capture(self):
        for account in ['-vYbtz2ZL38', '_leading_underscore']:
            config = {'sites': [{'id': account, 'domain': 'audit.example.test', 'root': '/home/litecp/audit/public_html'}]}
            with patch.object(source.os, 'geteuid', return_value=0, create=True), patch('builtins.open', unittest.mock.mock_open(read_data=json.dumps(config))), patch.object(source.pathlib.Path, 'mkdir', side_effect=RuntimeError('capture reached')):
                with self.assertRaisesRegex(RuntimeError, 'capture reached'):
                    source.export({'platform':'litecp','mode':'capture','account':account,'job':'abcdefghijklmnop'})

    def test_litecp_blank_website_capture_needs_no_database(self):
        settings = {'memory_limit': '256M', 'max_file_uploads': '40'}
        config = {'sites': [{'id': '-blank_site', 'domain': 'blank.example.test', 'root': '/home/litecp/blank.example.test/public_html', 'phpVersion': '7.4', 'phpSettings': settings}], 'databases': []}
        with patch.object(source.os, 'geteuid', return_value=0, create=True), patch('builtins.open', unittest.mock.mock_open(read_data=json.dumps(config))), patch.object(source.pathlib.Path, 'mkdir'), patch.object(source.pathlib.Path, 'resolve', return_value=pathlib.PurePosixPath('/home/litecp/blank.example.test/public_html')), patch.object(source.pathlib.Path, 'is_symlink', return_value=False), patch.object(source.pathlib.Path, 'is_dir', return_value=True), patch.object(source.os, 'chmod'), patch.object(source.tarfile, 'open') as archive, patch.object(source, 'describe', return_value={'path':'fixture.tar.gz','size':1,'sha256':'fixture'}), patch.object(source.subprocess, 'run') as run:
            result=source.export({'platform':'litecp','mode':'capture','account':'-blank_site','job':'abcdefghijklmnop'})
            run.assert_not_called()
            archive.return_value.__enter__.return_value.add.assert_called_once()
            self.assertEqual(archive.return_value.__enter__.return_value.add.call_args.kwargs['arcname'], 'public_html')
            self.assertEqual(result['native'],result['portable'])
            self.assertEqual(result['phpSettings'], settings)
            self.assertEqual(result['phpVersion'], '7.4')

    @patch.object(source, 'litecp_dump_binary', return_value='/usr/bin/mariadb-dump')
    def test_litecp_capture_exports_owned_and_primary_databases_only(self, dump_binary):
        config = {'sites':[{'id':'-audit','domain':'audit.example.test','root':'/home/litecp/audit/public_html','database':'primary_db'}], 'databases':[{'siteId':'-audit','name':'owned_db'},{'siteId':'other','name':'unrelated_db'}]}
        with patch.object(source.os,'geteuid',return_value=0,create=True), patch('builtins.open',unittest.mock.mock_open(read_data=json.dumps(config))), patch.object(source.pathlib.Path,'mkdir'), patch.object(source.pathlib.Path,'resolve',return_value=pathlib.PurePosixPath('/home/litecp/audit/public_html')), patch.object(source.pathlib.Path,'is_symlink',return_value=False), patch.object(source.pathlib.Path,'is_dir',return_value=True), patch.object(source.os,'chmod'), patch.object(source.tarfile,'open') as archive, patch.object(source,'describe',return_value={'path':'fixture.tar.gz'}), patch.object(source.subprocess,'run',return_value=types.SimpleNamespace(returncode=0)) as run:
            source.export({'platform':'litecp','mode':'capture','account':'-audit','job':'abcdefghijklmnop'})
            self.assertEqual([call.args[0][-1] for call in run.call_args_list], ['owned_db','primary_db'])
            self.assertTrue(all(call.args[0][0] == '/usr/bin/mariadb-dump' for call in run.call_args_list))
            names=[call.kwargs['arcname'] for call in archive.return_value.__enter__.return_value.add.call_args_list]
            self.assertEqual(names,['public_html','databases/owned_db.sql','databases/primary_db.sql'])

    def test_litecp_dump_tool_selection(self):
        with patch.object(source.shutil,'which',side_effect=lambda name: '/usr/bin/'+name):
            self.assertEqual(source.litecp_dump_binary(),'/usr/bin/mysqldump')
        with patch.object(source.shutil,'which',side_effect=lambda name: '/usr/bin/mariadb-dump' if name=='mariadb-dump' else None):
            self.assertEqual(source.litecp_dump_binary(),'/usr/bin/mariadb-dump')
        with patch.object(source.shutil,'which',return_value=None):
            with self.assertRaisesRegex(RuntimeError,'requires mysqldump or mariadb-dump'):
                source.litecp_dump_binary()

    def test_litecp_dump_error_reports_mysql_reason_without_dump_output(self):
        with tempfile.TemporaryDirectory() as directory:
            log = pathlib.Path(directory) / 'export.log'
            log.write_text('mysqldump: Got error: 1045: Access denied for fixture-user (using password: YES)\n', encoding='utf-8')
            message = source.litecp_dump_failure(log, 2)
            self.assertIn('rejected authentication (MySQL 1045)', message)
            self.assertIn(str(log), message)
            self.assertNotIn('fixture-user', message)
            log.write_text('write failed: No space left on device', encoding='utf-8')
            self.assertIn('source storage is full', source.litecp_dump_failure(log, 2))

    def test_plesk_subdomain_selects_referenced_parent_database_only(self):
        inventory = 'securese_jk\tsecureserver.top\nother_db\tsecureserver.top\ndirect_db\tapi.secureserver.top\n'
        with patch.object(source, 'command', return_value=inventory), patch.object(source.os, 'walk', return_value=[('/website', [], ['.env'])]), patch.object(source.pathlib.Path, 'is_symlink', return_value=False), patch.object(source.pathlib.Path, 'is_file', return_value=True), patch.object(source.pathlib.Path, 'stat', return_value=types.SimpleNamespace(st_size=100)), patch.object(source.pathlib.Path, 'read_text', return_value='DB_DATABASE=securese_jk\nDB_PASSWORD=private\n'):
            self.assertEqual(source.plesk_website_databases('/usr/sbin/plesk', 'api.secureserver.top', 'secureserver.top', pathlib.Path('/website')), ['direct_db', 'securese_jk'])

    def test_plesk_database_selection_does_not_export_unrelated_schemas(self):
        with patch.object(source, 'command', return_value='parent_db\tsecureserver.top\n'), patch.object(source.os, 'walk', return_value=[]):
            self.assertEqual(source.plesk_website_databases('/usr/sbin/plesk', 'blank.secureserver.top', 'secureserver.top', pathlib.Path('/website')), [])

    def test_plesk_subdomain_backup_uses_owning_subscription(self):
        with patch.object(source, 'command', return_value='secureserver.top\n') as run:
            self.assertEqual(source.plesk_backup_subscription('/usr/sbin/plesk', 'api.secureserver.top'), 'secureserver.top')
            query = run.call_args.args[0][-1]
            self.assertIn("site.name='api.secureserver.top'", query)
            self.assertIn('site.webspace_id', query)
            self.assertIn('site.parentDomainId', query)
        with patch.object(source, 'command', return_value=''):
            with self.assertRaisesRegex(RuntimeError, 'Cannot determine'):
                source.plesk_backup_subscription('/usr/sbin/plesk', 'api.secureserver.top')

    def test_plesk_discovery_supports_python36_subprocess(self):
        def legacy_run(args, **kwargs):
            self.assertNotIn('text', kwargs)
            self.assertNotIn('capture_output', kwargs)
            self.assertTrue(kwargs['universal_newlines'])
            self.assertEqual(args, ['/usr/sbin/plesk', 'bin', 'site', '--list'])
            return types.SimpleNamespace(returncode=0, stdout='example.com\nshop.example.com\n')
        with patch.object(source.os, 'geteuid', return_value=0, create=True), patch.object(source.shutil, 'which', return_value='/usr/sbin/plesk'), patch.object(source.subprocess, 'run', side_effect=legacy_run):
            result = source.export({'platform':'plesk', 'mode':'discover'})
        self.assertEqual(result['accounts'], [{'id':'example.com','domain':'example.com'}, {'id':'shop.example.com','domain':'shop.example.com'}])


    def test_cpanel_cleanup_removes_only_created_archives(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            native = root/'cpmove-example.tar.gz'
            portable = root/'cpanel-website.tar.gz'
            log = root/'export.log'
            other = root/'unrelated-backup.tar.gz'
            for path in (native, portable, log, other):
                path.write_bytes(b'test')
            self.assertEqual(source.cleanup_cpanel_export(root, 'example'), ['cpmove-example.tar.gz', 'cpanel-website.tar.gz'])
            self.assertFalse(native.exists())
            self.assertFalse(portable.exists())
            self.assertTrue(log.exists())
            self.assertTrue(other.exists())

    def test_cpanel_cleanup_rejects_archive_symlink(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            target = root/'outside.tar.gz'
            target.write_bytes(b'test')
            try:
                (root/'cpmove-example.tar.gz').symlink_to(target)
            except OSError:
                self.skipTest('symbolic links are unavailable')
            with self.assertRaisesRegex(RuntimeError, 'symbolic-link'):
                source.cleanup_cpanel_export(root, 'example')
            self.assertTrue(target.exists())

    def test_cpanel_portable_keeps_website_sql_private_app_and_excludes_account_data(self):
        with tempfile.TemporaryDirectory() as directory:
            archive=pathlib.Path(directory)/'native.tar.gz'
            portable=pathlib.Path(directory)/'portable.tar.gz'
            with tarfile.open(archive,'w:gz') as target:
                for name in ['cpmove-user/homedir/public_html/index.php','cpmove-user/mysql/user_db.sql','cpmove-user/homedir/sitemap-app/src/Crawler.php','cpmove-user/homedir/config.php','cpmove-user/homedir/mail/new/1:2,S','cpmove-user/homedir/.ssh/id_rsa','cpmove-user/mysql.sql']:
                    info=tarfile.TarInfo(name);info.size=4;target.addfile(info,io.BytesIO(b'test'))
                link=tarfile.TarInfo('cpmove-user/homedir/public_html/link');link.type=tarfile.SYMTYPE;link.linkname='/etc/shadow';target.addfile(link)
                conflict = 'cpmove-user/homedir/public_html/wp-content/upgrade/plugin/assets'
                info = tarfile.TarInfo(conflict)
                info.size = 4
                target.addfile(info, io.BytesIO(b'test'))
                info = tarfile.TarInfo(conflict)
                info.type = tarfile.DIRTYPE
                target.addfile(info)
            self.assertEqual(source.cpanel_portable(archive,portable),(1,2,1,False))
            with tarfile.open(portable) as result:
                self.assertEqual(result.getnames(),['public_html/index.php','mysql/user_db.sql','private_home/sitemap-app/src/Crawler.php','private_home/config.php','cpanel_account/mail/new/1%3A2,S','cpanel_account/format.json'])

    def test_cpanel_portable_keeps_laravel_env_without_account_secrets(self):
        with tempfile.TemporaryDirectory() as directory:
            archive=pathlib.Path(directory)/'native.tar.gz'
            portable=pathlib.Path(directory)/'portable.tar.gz'
            with tarfile.open(archive,'w:gz') as target:
                for name in ['account/homedir/.env','account/homedir/.ssh/id_rsa','account/homedir/public_html/index.php']:
                    info=tarfile.TarInfo(name); info.size=4; target.addfile(info,io.BytesIO(b'test'))
            source.cpanel_portable(archive,portable)
            with tarfile.open(portable) as result:
                self.assertEqual(result.getnames(),['private_home/.env','public_html/index.php','cpanel_account/format.json'])

    def test_cpanel_portable_exports_mail_metadata_messages_and_cron(self):
        with tempfile.TemporaryDirectory() as directory:
            archive = pathlib.Path(directory)/'native.tar.gz'
            portable = pathlib.Path(directory)/'portable.tar.gz'
            entries = {
                'cpmove-user/homedir/public_html/index.php': b'website',
                'cpmove-user/homedir/etc/example.test/shadow': b'sales:hashed:',
                'cpmove-user/homedir/etc/example.test/quota': b'sales:2097152',
                'cpmove-user/homedir/mail/example.test/sales/cur/message:2,S': b'mail',
                'cpmove-user/dnszones/example.test.db': b'@ IN NS ns1.example.test.',
                'cpmove-user/cron/user': b'*/5 * * * * /usr/bin/php task.php',
                'cpmove-user/homedir/etc/private-secret': b'excluded',
                'cpmove-user/homedir/.ssh/id_rsa': b'excluded',
            }
            with tarfile.open(archive, 'w:gz') as target:
                for name, value in entries.items():
                    info = tarfile.TarInfo(name)
                    info.size = len(value)
                    target.addfile(info, io.BytesIO(value))
            source.cpanel_portable(archive, portable, '/home/user')
            with tarfile.open(portable) as result:
                names = result.getnames()
                self.assertIn('cpanel_account/etc/example.test/shadow', names)
                self.assertIn('cpanel_account/mail/example.test/sales/cur/message%3A2,S', names)
                self.assertIn('cpanel_account/cron/user', names)
                self.assertIn('cpanel_account/dns/example.test.db', names)
                self.assertFalse(any('private-secret' in name or 'id_rsa' in name for name in names))
                self.assertEqual(json.load(result.extractfile('cpanel_account/format.json')), {'version':1, 'sourceHome':'/home/user'})

    @patch.object(source.os,'geteuid',return_value=0,create=True)
    @patch.object(source.pathlib.Path,'is_file',return_value=True)
    @patch.object(source,'command')
    def test_cpanel_discovery_parses_native_account_inventory(self,command,*unused):
        command.return_value=json.dumps({'metadata':{'result':1},'data':{'acct':[{'user':'example','domain':'example.test'}]}})
        result=source.export({'platform':'cpanel','mode':'discover'})
        self.assertEqual(result['accounts'],[{'id':'example','domain':'example.test'}])
        self.assertEqual(command.call_args.args[0],['/usr/local/cpanel/bin/whmapi1','--output=json','listaccts'])

    @patch.object(source.os,'geteuid',return_value=0,create=True)
    @patch.object(source.pathlib.Path,'is_file',return_value=True)
    @patch.object(source,'command',return_value='{"metadata":{"result":0}}')
    def test_failed_provider_discovery_does_not_invent_accounts(self,*unused):
        with self.assertRaisesRegex(RuntimeError,'rejected'):
            source.export({'platform':'cpanel','mode':'discover'})

    def test_cpanel_capture_checks_only_the_selected_local_account(self):
        account = types.SimpleNamespace(pw_uid=1001, pw_dir='/home/example')
        pwd = types.SimpleNamespace(getpwnam=unittest.mock.Mock(return_value=account))
        with patch.dict(sys.modules, {'pwd': pwd}), \
                patch.object(source.os, 'geteuid', return_value=0, create=True), \
                patch.object(source.pathlib.Path, 'is_file', return_value=True, autospec=True) as is_file, \
                patch.object(source.pathlib.Path, 'is_symlink', return_value=False), \
                patch.object(source.pathlib.Path, 'mkdir'), \
                patch('builtins.open', unittest.mock.mock_open()), \
                patch.object(source.os, 'chmod'), \
                patch.object(source.subprocess, 'run', return_value=types.SimpleNamespace(
                    stdout='{"result":{"status":1,"data":[]}}', stderr='')) as uapi, \
                patch.object(source, 'command') as command, \
                patch.object(source, 'describe', return_value={'path':'fixture'}), \
                patch.object(source, 'cpanel_portable', return_value=(1, 0, 0, False)) as portable:
            result = source.export({'platform':'cpanel','mode':'capture','account':'example','job':'abcdefghijklmnop'})
        pwd.getpwnam.assert_called_once_with('example')
        self.assertEqual(is_file.call_args_list[0].args[0], pathlib.Path('/var/cpanel/users/example'))
        self.assertEqual(uapi.call_args.args[0], ['/usr/local/cpanel/bin/whmapi1', '--output=json', 'list_mysql_databases_and_users', 'user=example'])
        self.assertEqual(uapi.call_args.kwargs['timeout'], 15)
        self.assertEqual(command.call_count, 1)
        self.assertEqual(command.call_args.args[0][:2], ['/usr/local/cpanel/scripts/pkgacct','example'])
        self.assertEqual(portable.call_args.args[2], '/home/example')
        self.assertIsNotNone(result['portable'])

    def test_cpanel_capture_stops_before_creating_archive_on_confirmed_missing_map(self):
        request = {'platform':'cpanel','mode':'capture','account':'example','job':'abcdefghijklmnop'}
        diagnostics = (
            ('{"metadata":{"result":1,"reason":"OK"},"data":{}}', 'The cPanel user "example" does not exist in the database map.'),
            (json.dumps({'metadata': {'result': 0, 'reason': 'Cpanel::Exception::Database::CpuserNotInMap/(XID private-token)'}}), ''),
        )
        for stdout, stderr in diagnostics:
            with self.subTest(stdout=bool(stdout)), \
                    patch.object(source.os, 'geteuid', return_value=0, create=True), \
                    patch.object(source, 'cpanel_account_home', return_value='/home/example'), \
                    patch.object(source, 'cpanel_blank_root_candidate', return_value=True), \
                    patch.object(source, 'cpanel_database_map_preview_empty', return_value=False), \
                    patch.object(source.pathlib.Path, 'mkdir') as mkdir, \
                    patch.object(source, 'command') as command, \
                    patch.object(source.subprocess, 'run', return_value=types.SimpleNamespace(stdout=stdout, stderr=stderr)):
                with self.assertRaisesRegex(RuntimeError, 'missing from the source cPanel database map') as failure:
                    source.export(request)
                self.assertNotIn('private-token', str(failure.exception))
                mkdir.assert_not_called()
                command.assert_not_called()

    def test_cpanel_database_map_check_defers_inconclusive_results_to_native_capture(self):
        cases = (
            types.SimpleNamespace(stdout='{"metadata":{"result":0}}', stderr='unsupported command'),
            types.SimpleNamespace(stdout='not json', stderr='temporary database error'),
            types.SimpleNamespace(stdout='{"metadata":{"result":1},"data":{"database":"CpuserNotInMap"}}', stderr=''),
            FileNotFoundError(),
            source.subprocess.TimeoutExpired('whmapi1', 15),
        )
        with patch.object(source.subprocess, 'run', side_effect=cases):
            for case in cases:
                with self.subTest(case=case):
                    self.assertFalse(source.cpanel_database_map_missing('example'))

    def test_cpanel_blank_fallback_requires_explicit_empty_database_map_preview(self):
        banner = 'Operating in no-op mode; no changes will be made to your system.\n Done.\n---\n'
        for output, errors, code, expected in (
            (banner + 'MYSQL: {}\n', '', 0, True),
            (banner + 'MYSQL: {}\nPGSQL: {}\n', '', 0, True),
            (banner + 'MYSQL:\n  example_database: []\n', '', 0, False),
            (banner + 'MYSQL: {}\nPGSQL:\n  example_database: []\n', '', 0, False),
            (banner + 'MYSQL: {}\n', 'inventory incomplete', 0, False),
            (banner + 'MYSQL: {}\n', '', 1, False),
            ('MYSQL: {}\n', '', 0, False),
        ):
            with self.subTest(output=output, errors=errors, code=code), \
                    patch.object(source.subprocess, 'run', return_value=types.SimpleNamespace(
                        returncode=code, stdout=output, stderr=errors)) as preview:
                self.assertEqual(source.cpanel_database_map_preview_empty('example'), expected)
                self.assertEqual(preview.call_args.args[0], ['/usr/local/cpanel/scripts/rebuild_dbmap', 'example', '--noop'])

    def test_cpanel_blank_capture_uses_narrow_fallback_and_offers_empty_root_for_restore(self):
        request = {'platform': 'cpanel', 'mode': 'capture', 'account': 'example', 'job': 'abcdefghijklmnop'}
        with patch.object(source.os, 'geteuid', return_value=0, create=True), \
                patch.object(source, 'cpanel_account_home', return_value='/home/example'), \
                patch.object(source, 'cpanel_database_map_missing', return_value=True), \
                patch.object(source, 'cpanel_blank_root_candidate', return_value=True), \
                patch.object(source, 'cpanel_database_map_preview_empty', return_value=True) as preview, \
                patch.object(source.pathlib.Path, 'mkdir'), \
                patch.object(source.pathlib.Path, 'is_file', return_value=True), \
                patch.object(source.pathlib.Path, 'is_symlink', return_value=False), \
                patch('builtins.open', unittest.mock.mock_open()), \
                patch.object(source.os, 'chmod'), \
                patch.object(source, 'command') as command, \
                patch.object(source, 'describe', side_effect=lambda path: path.name), \
                patch.object(source, 'cpanel_portable', return_value=(0, 0, 0, True)) as portable:
            result = source.export(request)
            self.assertEqual(preview.call_count, 2)
            self.assertEqual(command.call_args.args[0][:3], ['/usr/local/cpanel/scripts/pkgacct', '--skipmysql', 'example'])
            self.assertIsNone(portable.call_args.args[3])
            self.assertTrue(portable.call_args.kwargs['blank_only'])
            self.assertEqual(result['portable'], 'cpanel-website.tar.gz')
            self.assertNotIn('cpanel_database_inventory_empty', result)

    def test_cpanel_empty_recreation_requires_provider_proof_and_no_dumps(self):
        request = {'platform': 'cpanel', 'mode': 'capture', 'account': 'example',
                   'job': 'abcdefghijklmnop', 'recreate_empty_databases': 'true'}
        for missing_map, preview_empty, inventory, native, expected in (
            (True, True, [], set(), True),
            (True, True, [], {'example_db'}, False),
            (False, True, [], set(), True),
            (False, False, [], set(), False),
            (False, True, [{'database': 'example_db'}], set(), False),
            (False, True, [{'database': 'example_db'}], {'example_db'}, False),
            (False, True, None, set(), False),
        ):
            def run(args, log=None):
                return json.dumps({'result': {'status': 1, 'data': inventory}}) if args[0].endswith('/uapi') else ''

            def create_portable(archive, portable, source_home, supplement, blank_only):
                self.assertFalse(blank_only)
                supplement(None, native)
                return 1, 1, 0, True

            with self.subTest(missing_map=missing_map, preview=preview_empty, inventory=inventory, native=native), \
                    patch.object(source.os, 'geteuid', return_value=0, create=True), \
                    patch.object(source, 'cpanel_account_home', return_value='/home/example'), \
                    patch.object(source, 'cpanel_database_map_missing', return_value=missing_map), \
                    patch.object(source, 'cpanel_blank_root_candidate', return_value=False) as blank_root, \
                    patch.object(source, 'cpanel_database_map_preview_empty', return_value=preview_empty) as preview, \
                    patch.object(source.pathlib.Path, 'mkdir'), \
                    patch.object(source.pathlib.Path, 'is_file', return_value=True), \
                    patch.object(source.pathlib.Path, 'is_symlink', return_value=False), \
                    patch('builtins.open', unittest.mock.mock_open()), \
                    patch.object(source.os, 'chmod'), \
                    patch.object(source, 'command', side_effect=run) as command, \
                    patch.object(source.shutil, 'which', return_value=None), \
                    patch.object(source, 'describe', side_effect=lambda path: path.name), \
                    patch.object(source, 'cpanel_portable', side_effect=create_portable):
                result = source.export(request)
                blank_root.assert_not_called()
                self.assertEqual(result.get('cpanel_database_inventory_empty', False), expected)
                self.assertEqual(result['portable'], 'cpanel-website.tar.gz')
                self.assertEqual('--skipmysql' in command.call_args_list[0].args[0], missing_map)
                if missing_map:
                    self.assertEqual(preview.call_count, 2)
                if inventory and not native:
                    self.assertTrue(any('Some account databases could not be exported.' in warning
                                        for warning in result['warnings']))

    def test_cpanel_empty_recreation_cannot_skip_missing_map_without_provider_proof(self):
        request = {'platform': 'cpanel', 'mode': 'capture', 'account': 'example',
                   'job': 'abcdefghijklmnop', 'recreate_empty_databases': 'true'}
        with patch.object(source.os, 'geteuid', return_value=0, create=True), \
                patch.object(source, 'cpanel_account_home', return_value='/home/example'), \
                patch.object(source, 'cpanel_database_map_missing', return_value=True), \
                patch.object(source, 'cpanel_database_map_preview_empty', return_value=False), \
                patch.object(source.pathlib.Path, 'mkdir') as mkdir:
            with self.assertRaisesRegex(RuntimeError, 'missing from the source cPanel database map'):
                source.export(request)
            mkdir.assert_not_called()

    def test_cpanel_blank_fallback_rechecks_captured_web_and_private_files(self):
        with tempfile.TemporaryDirectory() as directory:
            native = pathlib.Path(directory) / 'native.tar.gz'
            portable = pathlib.Path(directory) / 'portable.tar.gz'
            for extra in (None, 'public_html/nested/index.php', 'app/.env'):
                with self.subTest(extra=extra):
                    with tarfile.open(native, 'w:gz') as archive:
                        for name in ('public_html', 'public_html/cgi-bin'):
                            entry = tarfile.TarInfo('cpmove-example/homedir/' + name)
                            entry.type = tarfile.DIRTYPE
                            archive.addfile(entry)
                        for name, target in (('www', 'public_html'), ('access-logs', '/var/log/cpanel')):
                            entry = tarfile.TarInfo('cpmove-example/homedir/' + name)
                            entry.type, entry.linkname = tarfile.SYMTYPE, target
                            archive.addfile(entry)
                        for name in filter(None, ('public_html/php.ini', extra)):
                            entry = tarfile.TarInfo('cpmove-example/homedir/' + name)
                            entry.size = 4
                            archive.addfile(entry, io.BytesIO(b'test'))
                    if extra:
                        with self.assertRaisesRegex(RuntimeError, 'captured website is not blank'):
                            source.cpanel_portable(native, portable, blank_only=True)
                    else:
                        self.assertEqual(source.cpanel_portable(native, portable, blank_only=True), (1, 0, 0, True))

    def test_cpanel_cleanup_uses_only_the_root_owned_job_directory(self):
        request = {'platform':'cpanel','mode':'cleanup','account':'example','job':'abcdefghijklmnop'}
        owner = types.SimpleNamespace(st_mode=stat.S_IFDIR | 0o700, st_uid=0)
        with patch.object(source.os, 'geteuid', return_value=0, create=True), \
                patch.object(source.pathlib.Path, 'lstat', return_value=owner), \
                patch.object(source, 'command') as command, \
                patch.object(source, 'cleanup_cpanel_export', return_value=[]) as cleanup:
            source.export(request)
            cleanup.assert_called_once_with(pathlib.Path('/root/litecp-export-abcdefghijklmnop'), 'example')
            command.assert_not_called()
            owner.st_uid = 1001
            with self.assertRaisesRegex(RuntimeError, 'unsafe'):
                source.export(request)
            self.assertEqual(cleanup.call_count, 1)

    def test_cpanel_capture_reports_safe_pkgacct_diagnostics(self):
        request = {'platform':'cpanel','mode':'capture','account':'example','job':'abcdefghijklmnop'}
        log_path = pathlib.Path('/root') / 'litecp-export-abcdefghijklmnop' / 'export.log'
        missing_map = 'the account is missing from the source cPanel database map; repair the map on the source before retrying'
        with patch.object(source.os, 'geteuid', return_value=0, create=True), \
                patch.object(source, 'cpanel_account_home', return_value='/home/example'), \
                patch.object(source, 'cpanel_database_map_missing', return_value=False), \
                patch.object(source.pathlib.Path, 'mkdir'), \
                patch('builtins.open', unittest.mock.mock_open()), \
                patch.object(source.os, 'chmod'), \
                patch.object(source, 'command', side_effect=source.SourceCommandError('pkgacct', 23)):
            for output, reason in (
                (b'Cpanel::Exception::Database::CpuserNotInMap/(XID test) private-account', missing_map),
                (b'ERROR: The cPanel user "private-account" does not exist in the database map.', missing_map),
                (b'write: Disk quota exceeded', 'the source server is out of disk space or quota'),
                (b'write: Read-only file system', 'the source reported a read-only filesystem'),
                (b"mysqldump: Access denied for user 'private-account'", 'the source database rejected authentication or access'),
                (b"mysqldump: Can't connect to local MySQL server", 'pkgacct could not connect to the source database'),
                (b'tar: Permission denied', 'pkgacct reported a source permission error'),
                (b'tar: Input/output error', 'pkgacct reported a source storage I/O error'),
                (b'provider-specific error with private text', ''),
                (b'Disk quota exceeded\n' + b' ' * 65536, ''),
            ):
                with self.subTest(reason=reason), patch.object(source.pathlib.Path, 'open', return_value=io.BytesIO(output)):
                    with self.assertRaises(RuntimeError) as failure:
                        source.export(request)
                    detail = f': {reason}' if reason else ''
                    self.assertEqual(str(failure.exception), f'cPanel capture failed (pkgacct exit 23){detail}. Review the source export log at {log_path}.')

    def test_cpanel_capture_reports_timeout_without_raw_command(self):
        request = {'platform':'cpanel','mode':'capture','account':'example','job':'abcdefghijklmnop'}
        log_path = pathlib.Path('/root') / 'litecp-export-abcdefghijklmnop' / 'export.log'
        with patch.object(source.os, 'geteuid', return_value=0, create=True), \
                patch.object(source, 'cpanel_account_home', return_value='/home/example'), \
                patch.object(source, 'cpanel_database_map_missing', return_value=False), \
                patch.object(source.pathlib.Path, 'mkdir'), \
                patch('builtins.open', unittest.mock.mock_open()), \
                patch.object(source.os, 'chmod'), \
                patch.object(source, 'command', side_effect=source.subprocess.TimeoutExpired(['pkgacct', 'private-account'], 5400)):
            with self.assertRaises(RuntimeError) as failure:
                source.export(request)
            self.assertEqual(str(failure.exception), f'cPanel capture timed out. Review the source export log at {log_path}.')

    @patch.object(source.os,'geteuid',return_value=0,create=True)
    @patch.object(source.shutil,'which',return_value='/usr/sbin/plesk')
    @patch.object(source,'command',return_value='example.test\nsecond.test\nshop.example.test\nexample.test\n')
    def test_plesk_full_site_inventory(self,command,*unused):
        result=source.export({'platform':'plesk','mode':'discover'})
        self.assertEqual([x['id'] for x in result['accounts']],['example.test','second.test','shop.example.test'])
        self.assertEqual(command.call_args.args[0],['/usr/sbin/plesk','bin','site','--list'])

    @patch.object(source.os,'geteuid',return_value=0,create=True)
    @patch.object(source.pathlib.Path,'mkdir')
    def test_unsafe_account_cannot_start_source_backup(self,mkdir,*unused):
        with self.assertRaisesRegex(RuntimeError,'Invalid account identifier'):
            source.export({'platform':'cpanel','mode':'capture','account':'other;command','job':'abcdefghijklmnop'})
        mkdir.assert_not_called()

    @patch.object(source.os,'geteuid',return_value=0,create=True)
    @patch.object(source.pathlib.Path,'is_file',return_value=False)
    @patch.object(source.pathlib.Path,'mkdir')
    def test_missing_cpanel_account_cannot_start_source_backup(self,mkdir,*unused):
        with patch.dict(sys.modules, {'pwd': types.SimpleNamespace()}):
            with self.assertRaisesRegex(RuntimeError,'no longer available'):
                source.export({'platform':'cpanel','mode':'capture','account':'missing','job':'abcdefghijklmnop'})
        mkdir.assert_not_called()

    @patch.object(source.os,'geteuid',return_value=1000,create=True)
    def test_non_root_source_is_rejected(self,*unused):
        with self.assertRaisesRegex(RuntimeError,'Root SSH'):
            source.export({'platform':'cpanel','mode':'discover'})

if __name__=='__main__':
    unittest.main()
