#!/usr/bin/env python3
"""Create a deployment archive for one token-dashboard-agent target."""

from __future__ import annotations

import re
import sys
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


ROOT = Path(__file__).resolve().parent.parent
USAGE = "Usage: python scripts/package-agent.py <version> <linux|windows> <amd64|arm64>"
OS_NAMES = {"linux", "windows"}
ARCH_NAMES = {"amd64", "arm64"}


def required_file(path: Path, description: str) -> bytes:
    if not path.is_file():
        raise ValueError(f"{description} not found: {path}")
    return path.read_bytes()


def zip_entry(name: str, data: bytes, mode: int) -> tuple[ZipInfo, bytes]:
    # Keep archives reproducible and preserve Unix executable permissions for
    # the Linux binary when a Unix-aware extractor is used.
    info = ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
    info.create_system = 3  # Unix
    info.external_attr = mode << 16
    info.flag_bits |= 0x800  # UTF-8 names
    info.compress_type = ZIP_DEFLATED
    return info, data


def package_agent(version: str, os_name: str, arch: str) -> Path:
    binary_name = "token-dashboard-agent.exe" if os_name == "windows" else "token-dashboard-agent"
    guide_name = "README-windows-ja.md" if os_name == "windows" else "README-linux-ja.md"
    bin_dir = ROOT / "bin"
    agent_dir = ROOT / "build" / "agent"
    entries: list[tuple[ZipInfo, bytes]] = [
        zip_entry(
            binary_name,
            required_file(bin_dir / binary_name, "agent binary"),
            0o100644 if os_name == "windows" else 0o100755,
        ),
        zip_entry(
            "agent.example.json",
            required_file(agent_dir / "agent.example.json", "agent config example"),
            0o100644,
        ),
        zip_entry(
            guide_name,
            required_file(agent_dir / guide_name, "installation guide"),
            0o100644,
        ),
    ]
    if os_name == "linux":
        entries.append(
            zip_entry(
                "token-dashboard-agent.service",
                required_file(agent_dir / "token-dashboard-agent.service", "systemd user service example"),
                0o100644,
            )
        )

    output = bin_dir / f"token-dashboard-agent-{version}-{os_name}-{arch}.zip"
    bin_dir.mkdir(parents=True, exist_ok=True)
    with ZipFile(output, "w", compression=ZIP_DEFLATED, compresslevel=9) as archive:
        for info, data in entries:
            archive.writestr(info, data)
    print(f"Created {output}")
    return output


def main(args: list[str]) -> int:
    if len(args) != 3:
        raise ValueError(USAGE)
    version, os_name, arch = args
    if re.fullmatch(r"\d+\.\d+\.\d+", version) is None:
        raise ValueError(f"version must be major.minor.patch: {version}")
    if os_name not in OS_NAMES:
        raise ValueError(f"unsupported OS: {os_name}")
    if arch not in ARCH_NAMES:
        raise ValueError(f"unsupported architecture: {arch}")
    package_agent(version, os_name, arch)
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main(sys.argv[1:]))
    except (OSError, ValueError) as error:
        print(f"package-agent: {error}", file=sys.stderr)
        raise SystemExit(1)
