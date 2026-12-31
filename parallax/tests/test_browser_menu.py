"""Check command allocation and both Chromium desktop menu implementations."""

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

    def test_remote_desktop_is_in_both_app_menus(self):
        ui = CHROME / "browser/ui"
        classic = (ui / "toolbar/app_menu_model.cc").read_text()
        current = (ui / "views/app_menu/action_app_menu_manager.cc").read_text()
        registered = (ui / "browser_actions.cc").read_text()
        for command in ("ACCESS", "SUPPORT", "DESKTOP_MENU"):
            self.assertIn("IDC_PARALLAX_REMOTE_" + command, classic)
        for name in ("DesktopSubmenu", "Access", "Support"):
            self.assertIn("kActionParallaxRemote" + name, registered)
        self.assertRegex(
            current,
            r"(?s)\.AddSubmenu\(\s*kActionParallaxRemoteDesktopSubmenu,[^}]*"
            r"\.AddAction\(kActionParallaxRemoteAccess\)\s*"
            r"\.AddAction\(kActionParallaxRemoteSupport\)",
        )

    def test_action_menu_clicks_have_metrics_cases(self):
        # Unhandled actions hit NOTREACHED on invocation, even in release builds.
        source = (CHROME / "browser/ui/views/app_menu/action_app_menu_metrics.cc").read_text()
        dispatch = source.split("void ActionAppMenuMetrics::LogMenuActionWithId(", 1)[1]
        for name in ("Access", "Support"):
            self.assertIn("case kActionParallaxRemote" + name + ":", dispatch)

    def test_access_opens_account_computers(self):
        constants = (CHROME / "common/url_constants.h").read_text()
        self.assertRegex(constants, r'kParallaxRemoteAccessURL\[\]\s*=\s*"https://slipstream\.codes/station/computers";')
