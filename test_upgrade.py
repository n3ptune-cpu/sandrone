import json, pathlib, tempfile, unittest
from upgrade import deployment_from, environment_text, check_envfile, check_idle, check_schedules, source_version, validate_deployment, check_listener

class UpgradeTest(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory()
        self.root=pathlib.Path(self.temp.name)
        self.addCleanup(self.temp.cleanup)
        (self.root/'main.go').write_text('var address = "192.0.2.20:17890"\nvar publicHost = "console.example.com"\nvar trustedProxy = "192.0.2.21"\nvar target = "desktop"\n')
        (self.root/'targets.go').write_text('var primaryVM = "desktop-target"\n')
        (self.root/'deployment.go').write_text('var controllerHost = "192.0.2.22"\nvar deploymentLabel = "Local"\n')
        (self.root/'web').mkdir()
        (self.root/'web/index.html').write_text('<p>NOCA v0.8.0</p>')
        self.values=deployment_from(self.root,{})
    def test_legacy_and_override(self):
        self.assertEqual(source_version(self.root),'v0.8.0')
        actual=deployment_from(self.root,{'SANDRONE_PUBLIC_HOST':'custom.example.com'})
        self.assertEqual(actual['SANDRONE_PUBLIC_HOST'],'custom.example.com')
        with self.assertRaises(ValueError):
            deployment_from(self.root,{'SANDRONE_LISTEN':'0.0.0.0:17890'})
        with self.assertRaises(ValueError):
            deployment_from(self.root,{'SANDRONE_LABEL':'bad\nOther=1'})
    def test_environment_preservation(self):
        p=self.root/'deployment.env'
        self.assertFalse(check_envfile(p,self.values))
        p.write_text(environment_text(self.values));p.chmod(0o600)
        self.assertTrue(check_envfile(p,self.values))
        altered=dict(self.values,SANDRONE_LABEL='Changed')
        with self.assertRaises(ValueError):
            check_envfile(p,altered)
        p.chmod(0o644)
        with self.assertRaises(ValueError):
            check_envfile(p,self.values)
    def test_idle_and_binding(self):
        sandboxes={'sandboxes':[dict(id='desktop',linked_vm='desktop-target',state='ready',interface='regular',agent_runtime='native',image_verification_skipped=False)]}
        def runner(args, **kw):
            return json.dumps(sandboxes if args[1]=='-o' else {'tasks':[{'state':'completed'}]})
        check_idle(self.values,runner)
        sandboxes['sandboxes'][0]['linked_vm']='other'
        with self.assertRaises(ValueError):
            check_idle(self.values,runner)
        sandboxes['sandboxes'][0]['linked_vm']='desktop-target'
        def busy(args, **kw):
            return json.dumps(sandboxes if args[1]=='-o' else {'tasks':[{'state':'running'}]})
        with self.assertRaises(ValueError):
            check_idle(self.values,busy)
    def test_proxy_only_listener(self):
        def runner(args, **kw):
            self.assertEqual(args, ['ss','-H','-ltnp'])
            return 'LISTEN 0 4096 192.0.2.20:17890 0.0.0.0:* users:(("sandrone",pid=321,fd=3))\n'
        check_listener('192.0.2.20',17890,321,runner)
        for host,port,pid in [('127.0.0.1',17890,321),('192.0.2.20',17891,321),('192.0.2.20',17890,32)]:
            with self.assertRaises(ValueError):
                check_listener(host,port,pid,runner)
        def ipv6(args, **kw):
            return 'LISTEN 0 4096 [2001:db8::1]:17890 [::]:* users:(("sandrone",pid=321,fd=3))\n'
        check_listener('2001:db8::1',17890,321,ipv6)
        for line in ('LISTEN 0 4096 0.0.0.0:17890 0.0.0.0:* users:(("sandrone",pid=321,fd=3))', 'LISTEN 0 4096 192.0.2.20:17890 0.0.0.0:*'):
            with self.assertRaises(ValueError):
                check_listener('192.0.2.20',17890,321,lambda *a, **k: line)
    def test_schedules(self):
        p=self.root/'schedules.json'
        check_schedules(self.root)
        p.write_text('[{"enabled":false}]');p.chmod(0o600)
        check_schedules(self.root)
        p.write_text('[{"enabled":true}]')
        with self.assertRaises(ValueError):
            check_schedules(self.root)


if __name__=='__main__':
    unittest.main()
