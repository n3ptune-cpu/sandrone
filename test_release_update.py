import json, pathlib, subprocess, tempfile, unittest
from release_update import verify_manifest, verify_artifact, version_key, channel_ok, check_url, fetch

class ReleaseTest(unittest.TestCase):
    def test_signed_bundle(self):
        with tempfile.TemporaryDirectory() as tmp:
            d=pathlib.Path(tmp)
            key=d/'private.pem'
            pub=d/'release.pub'
            subprocess.run(['openssl','genpkey','-algorithm','ED25519','-out',str(key)],check=True)
            key.chmod(0o600)
            subprocess.run(['openssl','pkey','-in',str(key),'-pubout','-out',str(pub)],check=True)
            artifact=d/'sandrone-v0.9.1-upgrade.sh'
            artifact.write_bytes(b'#!/bin/bash\nexit 0\n')
            subprocess.run(['python3',str(pathlib.Path(__file__).with_name('sign_release.py')),'--from-version','v0.9.0','--version','v0.9.1','--key',str(key),'--installer',str(artifact)],check=True,capture_output=True)
            manifest=verify_manifest(d,pub,'v0.9.0','stable')
            self.assertEqual(verify_artifact(d,manifest),artifact)
            with self.assertRaises(ValueError):
                verify_manifest(d,pub,'v0.8.0','stable')
            with self.assertRaises(ValueError):
                verify_manifest(d,pub,'v0.9.1','stable')
            artifact.write_bytes(b'corrupt')
            with self.assertRaises(ValueError):
                verify_artifact(d,manifest)
            m=d/'manifest.json'
            data=json.loads(m.read_bytes())
            data['version']='v9.9.9'
            m.write_text(json.dumps(data))
            with self.assertRaises(ValueError):
                verify_manifest(d,pub,'v0.9.0','stable')
    def test_channels(self):
        self.assertFalse(channel_ok('v1.0.0-dev.1','stable'))
        self.assertTrue(channel_ok('v1.0.0-dev.1','development'))
        self.assertLess(version_key('v1.0.0-dev.2'),version_key('v1.0.0'))
        with self.assertRaises(ValueError):
            version_key('../../bad')
    def test_download_boundaries(self):
        for url in ('http://github.com/x','https://github.com.evil.example/x','https://user:pass@github.com/x','https://github.com:1234/x','file:///etc/passwd'):
            with self.assertRaises(ValueError):
                check_url(url)
        check_url('https://release-assets.githubusercontent.com/example')
        with self.assertRaises(ValueError):
            fetch('owner/repo','v1.0.0',pathlib.Path('/tmp'),'../../evil',8192)

if __name__ == '__main__':
    unittest.main()
