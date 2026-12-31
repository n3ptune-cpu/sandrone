import subprocess
import unittest
from unittest.mock import patch

from setup_images import configure


@patch("setup_images.subprocess.run")
class SetupImagesTest(unittest.TestCase):
    def test_registration(self, run):
        run.return_value.stdout = '{"server":"sandrone","transport":"stdio","tool_count":1}'
        configure("demo")
        add, sync, check = [c.args[0] for c in run.call_args_list]
        self.assertEqual(add[:4], ["noca", "mcp", "add", "sandrone"])
        self.assertNotIn("--replace", add)
        self.assertEqual(add[add.index("--execution-host")+1], "agent")
        self.assertEqual(add[-4:-1], ["--", "-I", "-c"])
        self.assertIn("def read_image(", add[-1])
        self.assertEqual(sync, ["noca", "sandbox", "mcp", "sync", "demo"])
        self.assertEqual(check[check.index("--sandbox")+1], "demo")

    def test_preserve_registration(self, run):
        run.side_effect = subprocess.CalledProcessError(1, ["noca"])
        with self.assertRaises(subprocess.CalledProcessError):
            configure("demo")
        self.assertEqual(run.call_count, 1)

    def test_bad_catalog(self, run):
        run.return_value.stdout = '{"tool_count":0}'
        with self.assertRaises(ValueError):
            configure("demo", existing=True)
        self.assertEqual(run.call_count, 2)
