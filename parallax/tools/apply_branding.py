#!/usr/bin/env python3
"""Apply the reviewed Parallax branding delta to Chromium 159.0.8154.113.

Only exact upstream inputs or final outputs are accepted.
This deliberately fails on source drift instead of guessing at a new Chromium
revision. Run after source extraction, before local edits to the covered files.
All inputs are validated before staging any output; replacements are atomic per
file. --check is read-only and exits 1 when branding still needs to be applied.

Linux browser identity and visible Parallax Station product names are covered. Internal
chrome executable and URL scheme names, upstream credits, and macOS/Windows
installation identities remain upstream. GRIT falls back to English for changed
strings without translations.
"""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import hashlib
import os
from pathlib import Path
import re
import stat
import sys
import tempfile
from typing import Callable
import xml.etree.ElementTree as ET


UPSTREAM_VERSION = "159.0.8154.113"
PRODUCT = "Parallax"
OS_PRODUCT = "Parallax Station"
COMPANY = "Parallax Web Services"


class BrandingError(ValueError):
    """The checkout is not an accepted input to this branding revision."""


def replace_once(text: str, old: str, new: str) -> str:
    """Replace one reviewed context, refusing absent or ambiguous contexts."""
    count = text.count(old)
    if count != 1:
        raise BrandingError(f"expected one occurrence of {old!r}; found {count}")
    return text.replace(old, new, 1)


def brand_identity(text: str) -> str:
    for key, old, new in (
        ("COMPANY_FULLNAME", "The Chromium Authors", COMPANY),
        ("COMPANY_SHORTNAME", "The Chromium Authors", COMPANY),
        ("PRODUCT_FULLNAME", "Chromium", PRODUCT),
        ("PRODUCT_SHORTNAME", "Chromium", PRODUCT),
        ("PRODUCT_INSTALLER_FULLNAME", "Chromium Installer", "Parallax Installer"),
        ("PRODUCT_INSTALLER_SHORTNAME", "Chromium Installer", "Parallax Installer"),
    ):
        text = replace_once(text, f"{key}={old}\n", f"{key}={new}\n")
    return text


# Keep the original XML byte layout and therefore comments, IDs, descriptions,
# translations, placeholders, and markup attributes. Parse before and after to
# validate structure; only actual message text outside example nodes is changed.
_MESSAGE = re.compile(
    r"<!--.*?-->|(?P<open><message\b(?:[^>\"']|\"[^\"]*\"|'[^']*')*>)"
    r"(?P<body>.*?)</message>", re.DOTALL,
)
_XML_TOKEN = re.compile(r"(<!--.*?-->|<(?:[^>\"']|\"[^\"]*\"|'[^']*')*>)", re.DOTALL)
_PRODUCT_WORD = re.compile(r"\bChromium\b")
_OS_PRODUCT_WORD = re.compile(r"\b(?:ChromiumOS|Chromium OS|ParallaxOS)\b")


def brand_messages(text: str) -> str:
    ET.fromstring(text)

    def transform(match: re.Match[str]) -> str:
        opening, body = match.group("open"), match.group("body")
        if opening is None:
            return match.group(0)
        name_match = re.search(r"\bname\s*=\s*([\"'])(.*?)\1", opening)
        if name_match is None:
            raise BrandingError("message is missing a quoted name")
        name = name_match.group(2)
        if name == "IDS_ABOUT_VERSION_COMPANY_NAME" and "The Chromium Authors" in body:
            body = replace_once(body, "The Chromium Authors", COMPANY)
        elif ("COPYRIGHT" not in name and "LICENSE" not in name
              and not body.strip().startswith("Not used in Chromium.")):
            tokens = _XML_TOKEN.split(body)
            example_depth = 0
            for index, token in enumerate(tokens):
                if token.startswith("<"):
                    if re.match(r"<ex(?:\s|>)", token):
                        example_depth += 1
                    elif re.match(r"</ex\s*>", token):
                        example_depth -= 1
                elif not example_depth:
                    token = _OS_PRODUCT_WORD.sub(OS_PRODUCT, token)
                    tokens[index] = _PRODUCT_WORD.sub(PRODUCT, token)
            body = "".join(tokens)
        return opening + body + "</message>"

    result = _MESSAGE.sub(transform, text)
    ET.fromstring(result)
    return result


def brand_linux_profile(text: str) -> str:
    return replace_once(
        text,
        '#else\n  std::string data_dir_basename = "chromium";\n#endif',
        '#else\n  std::string data_dir_basename = "parallax";\n#endif',
    )


def brand_linux_desktop(text: str) -> str:
    return replace_once(
        text,
        '  return "chromium-browser.desktop";\n#endif\n}',
        '  return "parallax.desktop";\n#endif\n}',
    )


def brand_linux_icon(text: str) -> str:
    # WM_CLASS already derives from GetDesktopName() in this upstream version.
    # The later GetDirectLaunchUrlScheme() is intentionally left untouched.
    return replace_once(
        text,
        '#else  // BUILDFLAG(CHROMIUM_BRANDING)\n'
        '  return "chromium-browser";\n#endif\n}',
        '#else  // BUILDFLAG(CHROMIUM_BRANDING)\n'
        '  return "parallax";\n#endif\n}',
    )


def brand_ash_system_name(text: str) -> str:
    # Ash owns its notification-source name separately from chrome/app strings.
    # Keep Google-branded branches and ChromiumOS Terms/license references intact.
    template = (
        '        <message name="IDS_ASH_MESSAGE_CENTER_SYSTEM_APP_NAME" '
        'desc="The source of a system-generated notification, as displayed to the user.">\n'
        '          ChromiumOS\n'
        '        </message>'
    )
    contexts = tuple(template.replace("          ChromiumOS\n", f"          {name}\n")
                     for name in ("ChromiumOS", "ParallaxOS"))
    if sum(text.count(context) for context in contexts) != 1:
        raise BrandingError("expected one reviewed Ash system-name context")
    old = next(context for context in contexts if context in text)
    final = template.replace("          ChromiumOS\n", f"          {OS_PRODUCT}\n")
    return replace_once(text, old, final)


@dataclass(frozen=True)
class Input:
    path: str
    upstream_sha256: str
    branded_sha256: str
    transform: Callable[[str], str]
    previous_sha256: tuple[str, ...] = ()


# Hashes of bytes from the official immutable 159.0.8154.113 source tag, obtained
# via https://chromium.googlesource.com/chromium/src/+/refs/tags/159.0.8154.113/ .
# Updating Chromium requires reviewing transformations and every accepted hash.
# Prior browser and OS branding is accepted only where an explicit migration hash
# is listed; arbitrary local modifications remain an error.
INPUTS = (
    Input("chrome/app/theme/chromium/BRANDING",
          "15ac20cb8744ebac0815961059231baefa71fd4ed3023cb2094aaf8a34ae423b",
          "d3cbfc28494d83d9ce667e9859ca28c95aa80f35161f8c83f9bcf24f46740446", brand_identity),
    Input("chrome/app/chromium_strings.grd",
          "c270ada903ecc0029a2a87522a24dc663c09f7954252b10f60de1781dffd7ae5",
          "f2ece5443e36b8d3a2459e3d7b8693de7949b069b7bdff200f69ce411f8e6734", brand_messages),
    Input("chrome/app/settings_chromium_strings.grdp",
          "da3329f0dad427af21760dfad0aa3ba47b421061e554e114ce073b9c6c7e006d",
          "20acca87f5c8b35821254467c7443a23346e73a0c945d7a45ee8ddf7a65416c6", brand_messages),
    Input("chrome/common/chrome_paths_linux.cc",
          "a3adc0c07581812d76331e100ff02ff8cd58140c87fe8c475cf0d3e9f728403b",
          "9586d2cf8cee45be5353eb623951852ac864c6998b7d8aeb380d6146d4307627", brand_linux_profile),
    Input("base/version_info/nix/version_extra_utils.cc",
          "35db3036c44a6a2bd57effaa25c5407b5806bd2e2dc06163deb55abd61111872",
          "4d3a252ad7e76c49f7661b7149c09f777d7ea16ee5179cbaa975b403d76a34c5", brand_linux_desktop),
    Input("chrome/browser/shell_integration_linux.cc",
          "be42ef38d366633d3337961d33307fa24275d66dc00e2c5717567dd0891d5b5f",
          "14fa7493af6a86767287b2b1489d97ab1feb528193265ee56806e08787580806", brand_linux_icon),
    Input("ash/ash_strings.grd",
          "b844745d467b0d483edbb3f97eb0df4ef272e72270ec43683823a63199ee4f2d",
          "3990c3f46864e41f0b0f533a9623fa6dd30612a19ee76198d0ac559b0fdd8c79", brand_ash_system_name),
)


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


@dataclass(frozen=True)
class Change:
    path: Path
    before: bytes
    after: bytes
    mode: int


def preflight(source_root: Path, inputs: tuple[Input, ...] | None = None) -> list[Change]:
    """Read and validate every covered file, returning the complete write plan."""
    root = source_root.resolve(strict=True)
    if inputs is None:
        inputs = INPUTS
    changes = []
    for entry in inputs:
        path = root / entry.path
        if path.is_symlink() or not path.is_file():
            raise BrandingError(f"required regular source file missing: {entry.path}")
        if root not in path.resolve().parents:
            raise BrandingError(f"source file escapes the checkout: {entry.path}")
        before = path.read_bytes()
        current = digest(before)
        if current == entry.branded_sha256:
            continue
        if current not in (entry.upstream_sha256, *entry.previous_sha256):
            raise BrandingError(
                f"source drift in {entry.path}: SHA-256 {current}; expected "
                f"Chromium {UPSTREAM_VERSION}, reviewed prior branding, or the final Parallax output"
            )
        after = entry.transform(before.decode("utf-8")).encode("utf-8")
        if digest(after) != entry.branded_sha256:
            raise BrandingError(f"unexpected branding output for {entry.path}")
        changes.append(Change(path, before, after, stat.S_IMODE(path.stat().st_mode)))
    return changes


def _stage(path: Path, data: bytes, mode: int) -> Path:
    fd, filename = tempfile.mkstemp(prefix=f".{path.name}.parallax-", dir=path.parent)
    temporary = Path(filename)
    try:
        with os.fdopen(fd, "wb") as stream:
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        temporary.chmod(mode)
    except BaseException:
        temporary.unlink(missing_ok=True)
        raise
    return temporary


def apply_changes(changes: list[Change]) -> None:
    """Stage all files, recheck concurrent edits, then atomically replace each."""
    staged: list[tuple[Change, Path]] = []
    replaced: list[Change] = []
    try:
        for change in changes:
            staged.append((change, _stage(change.path, change.after, change.mode)))
        for change, _ in staged:
            if change.path.read_bytes() != change.before:
                raise BrandingError(f"source changed after preflight: {change.path}")
        try:
            for change, temporary in staged:
                os.replace(temporary, change.path)
                replaced.append(change)
        except OSError:
            # This is a multi-file operation, not a filesystem transaction.
            # Restore files already replaced if a later replacement fails.
            for change in reversed(replaced):
                rollback = _stage(change.path, change.before, change.mode)
                try:
                    os.replace(rollback, change.path)
                finally:
                    rollback.unlink(missing_ok=True)
            raise
    finally:
        for _, temporary in staged:
            temporary.unlink(missing_ok=True)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-root", "--root", type=Path,
                        default=Path(__file__).resolve().parents[2] / "src")
    parser.add_argument("--check", action="store_true",
                        help="verify branding without writing (exit 1 if unapplied)")
    args = parser.parse_args(argv)
    try:
        changes = preflight(args.source_root)
        if args.check:
            if changes:
                print("Branding is required for:")
                for change in changes:
                    print(f"  {change.path.relative_to(args.source_root.resolve())}")
                return 1
            print(f"Parallax branding verified (Chromium {UPSTREAM_VERSION}).")
        else:
            apply_changes(changes)
            print(f"Parallax branding applied: {len(changes)} file(s) changed.")
        return 0
    except (OSError, UnicodeError, ET.ParseError, BrandingError) as exc:
        print(f"Branding failed: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
