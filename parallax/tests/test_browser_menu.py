"""Catch collisions with newly allocated Chromium commands before compiling."""

from pathlib import Path
import re
import unittest

CHROME = Path(__file__).resolve().parents[2] / "src/chrome"


class RemoteDesktopMenuTests(unittest.TestCase):
    def test_each_remote_command_has_its_own_id_and_action(self):
        header = (CHROME / "app/chrome_command_ids.h").read_text()
        actions = (CHROME / "browser/ui/actions/chrome_action_id.h").read_text()
        commands = re.findall(r"^#define\s+(IDC_\w+)\s+(\d+)\b", header, re.MULTILINE)
        for suffix in ("ACCESS", "SUPPORT", "DESKTOP_MENU"):
            name = "IDC_PARALLAX_REMOTE_" + suffix
            with self.subTest(name=name):
                ids = [number for command, number in commands if command == name]
                self.assertEqual(len(ids), 1)
                self.assertEqual([command for command, number in commands if number == ids[0]], [name])
                self.assertEqual(actions.count(", " + name + ")"), 1)

    def test_access_opens_account_computers(self):
        constants = (CHROME / "common/url_constants.h").read_text()
        self.assertRegex(constants, r'kParallaxRemoteAccessURL\[\]\s*=\s*"https://slipstream\.codes/station/computers";')
