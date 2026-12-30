import importlib.util
import pathlib
import sys
import types
import unittest
from unittest.mock import patch
# Windows validation does not execute the Linux-only lock or worker entry point.
if sys.platform == 'win32': sys.modules['fcntl'] = types.SimpleNamespace()
spec=importlib.util.spec_from_file_location('system_update',pathlib.Path(__file__).with_name('system-update.py'))
module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
class SystemUpdateTests(unittest.TestCase):
 def setUp(self):
  host=patch.object(pathlib.Path,'is_file',return_value=False)
  host.start()
  self.addCleanup(host.stop)
 def test_vault_check_after_selected_and_scheduled_upgrades(self):
  package='selinux-policy-targeted.noarch'
  data={'manager':'dnf','items':[{'name':package,'updateAvailable':True}]}
  for request in ({},{'packages':[package]}):
   with self.subTest(request=request),patch.object(module,'inventory',return_value=data),patch.object(module,'run') as run,patch.object(pathlib.Path,'is_file',return_value=True):
    module.update(request)
    self.assertIn('upgrade',run.call_args_list[0].args[0])
    self.assertEqual(run.call_args_list[1].args[0],['/usr/bin/python3','-I',str(module.ROOT/'repair-cockpit-vault.py')])
    self.assertEqual(run.call_count,2)
 def test_vault_check_after_noop_and_check_failure(self):
  with patch.object(module,'inventory',return_value={'manager':'dnf','items':[]}),patch.object(module,'run',side_effect=RuntimeError('detail')),patch.object(pathlib.Path,'is_file',return_value=True):
   with self.assertRaisesRegex(RuntimeError,'Cockpit vault label verification failed'):
    module.update({})
 def test_absent_vault_does_not_start_a_helper(self):
  with patch.object(pathlib.Path,'is_file',return_value=False),patch.object(module,'run') as run:
   module.verify_vault_label()
   run.assert_not_called()
 def test_dnf_version_comparison(self):
  def command(args,*unused):
   if args[0]=='rpm': return 'nginx.x86_64\t0:1.26.3-1\nopenssl.x86_64\t1:3.2.0-1\n'
   if 'repoquery' in args: return 'nginx.x86_64\t0:1.26.3-2\n'
   return ''
  with patch.object(module,'manager',return_value='dnf'),patch.object(module,'run',side_effect=command),patch.object(module,'save'):
   result=module.inventory();items={item['name']:item for item in result['items']}
   self.assertTrue(items['nginx.x86_64']['updateAvailable']);self.assertEqual(items['nginx.x86_64']['latest'],'0:1.26.3-2');self.assertFalse(items['openssl.x86_64']['updateAvailable'])
 def test_apt_selected_preserves_configs_and_forbids_removal(self):
  with patch.object(module,'inventory',return_value={'manager':'apt','items':[{'name':'nginx','updateAvailable':True}]}),patch.object(module,'run') as run:
   module.update({'packages':['nginx']});args=run.call_args.args[0]
   self.assertIn('--no-remove',args);self.assertIn('--only-upgrade',args);self.assertIn('Dpkg::Options::=--force-confold',args);self.assertEqual(args[-1],'nginx')
 def test_rejects_unknown_package_and_injection(self):
  with patch.object(module,'inventory',return_value={'manager':'dnf','items':[{'name':'nginx','updateAvailable':True}]}),patch.object(module,'run') as run:
   for name in ['--allowerasing','nginx; reboot','unknown']:
    with self.assertRaises(RuntimeError): module.update({'packages':[name]})
   run.assert_not_called()
 def test_source_waf_blocks_nginx_transaction(self):
  inventory={'manager':'dnf','items':[{'name':'nginx.x86_64','updateAvailable':True,'blocked':True},{'name':'openssl.x86_64','updateAvailable':True,'blocked':False}]}
  with patch.object(module,'inventory',return_value=inventory),patch.object(module,'run') as run:
   module.update({});self.assertIn('--exclude=nginx*',run.call_args.args[0])
   with self.assertRaises(RuntimeError):module.update({'packages':['nginx.x86_64']})
 def test_no_updates_runs_no_transaction(self):
  with patch.object(module,'inventory',return_value={'manager':'dnf','items':[]}),patch.object(module,'run') as run:
   module.update({});run.assert_not_called()
 def test_schedule_rejects_invalid_time(self):
  with self.assertRaises(RuntimeError):module.schedule({'frequency':'daily','time':'03:00\nreboot'})
if __name__=='__main__':unittest.main()
