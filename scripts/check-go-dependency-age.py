#!/usr/bin/env python3
"""Fail when a Go module version is newer than the release-age quarantine."""

import datetime
import json
import os
import subprocess
import sys
import urllib.parse
import urllib.request

QUARANTINE_DAYS = int(os.environ.get("DEPENDENCY_AGE_DAYS", "7"))
EXCEPTIONS_FILE = os.path.join(".github", "dependency-age-exceptions.txt")
PROXY = "https://proxy.golang.org"


def escape_module(path: str) -> str:
    escaped = []
    for char in path:
        if char == "!":
            escaped.append("!!")
        elif char.isupper():
            escaped.append("!" + char.lower())
        else:
            escaped.append(char)
    return "".join(escaped)


def load_exceptions() -> dict[str, tuple[datetime.date, str]]:
    exceptions: dict[str, tuple[datetime.date, str]] = {}
    if not os.path.exists(EXCEPTIONS_FILE):
        return exceptions
    with open(EXCEPTIONS_FILE, encoding="utf-8") as handle:
        for raw_line in handle:
            line = raw_line.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split(maxsplit=2)
            if len(parts) != 3:
                raise ValueError(f"bad exception line: {line}")
            module_version, expiry, reason = parts
            exceptions[module_version] = (datetime.date.fromisoformat(expiry), reason)
    return exceptions


def modules() -> list[dict]:
    output = subprocess.check_output(["go", "list", "-m", "-json", "all"], text=True)
    decoder = json.JSONDecoder()
    result = []
    index = 0
    while index < len(output):
        while index < len(output) and output[index].isspace():
            index += 1
        if index >= len(output):
            break
        item, index = decoder.raw_decode(output, index)
        result.append(item)
    return result


def release_time(path: str, version: str) -> datetime.datetime:
    escaped_path = urllib.parse.quote(escape_module(path), safe="/")
    escaped_version = urllib.parse.quote(version, safe="")
    url = f"{PROXY}/{escaped_path}/@v/{escaped_version}.info"
    with urllib.request.urlopen(url, timeout=30) as response:
        payload = json.load(response)
    return datetime.datetime.fromisoformat(payload["Time"].replace("Z", "+00:00"))


def main() -> int:
    today = datetime.datetime.now(datetime.timezone.utc)
    exceptions = load_exceptions()
    failures = []
    checked = 0

    for module in modules():
        if module.get("Main"):
            continue
        target = module.get("Replace") or module
        path = target.get("Path")
        version = target.get("Version")
        if not path or not version:
            continue
        checked += 1
        released = release_time(path, version)
        age = today - released
        if age >= datetime.timedelta(days=QUARANTINE_DAYS):
            continue
        key = f"{path}@{version}"
        exception = exceptions.get(key)
        if exception and exception[0] >= today.date():
            print(f"exception: {key} expires {exception[0]} ({exception[1]})")
            continue
        failures.append(
            f"{key} released {released.isoformat()} ({age.days}d old, need {QUARANTINE_DAYS}d)"
        )

    print(f"checked {checked} Go module versions against {QUARANTINE_DAYS}-day quarantine")
    if failures:
        print("dependency quarantine failures:", file=sys.stderr)
        for failure in failures:
            print(f"  {failure}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
