#!/usr/bin/env python3
"""Minimal xMochi json-v1 adapter around an existing ShellCheck check.

Usage from the snapshot/project root:
    python3 .xmochi/adapters/shellcheck_json.py scripts

Only regular *.sh files under the given directories (or explicit files) are
covered. ShellCheck findings are mapped to json-v1; because ShellCheck exits 1
on any finding, the adapter keeps that gate by reporting severity "error".
Tool/parse/scope failures exit 2 and never produce a complete passing report.
"""
import json
import os
import subprocess
import sys

ANALYSIS = "Shell"
RULE = "shellcheck"
VERSION = "1"
TOOL = "shellcheck-adapter@1"


def collect(paths):
    files = []
    for raw in paths:
        if os.path.isdir(raw):
            for dirpath, dirnames, filenames in os.walk(raw):
                dirnames[:] = sorted(d for d in dirnames if d not in (".git", ".xmochi"))
                for name in sorted(filenames):
                    if name.endswith(".sh"):
                        files.append(os.path.relpath(os.path.join(dirpath, name), ".").replace(os.sep, "/"))
        elif os.path.isfile(raw):
            files.append(os.path.relpath(raw, ".").replace(os.sep, "/"))
        else:
            print(f"adapter: path not found: {raw}", file=sys.stderr)
            return None
    return sorted(set(files))


def fail(message):
    print(f"adapter: {message}", file=sys.stderr)
    return 2


def main():
    files = collect(sys.argv[1:])
    if files is None:
        return 2
    if not files:
        return fail("no shell files in scope")
    try:
        proc = subprocess.run(
            ["shellcheck", "--format=json", "--", *files],
            capture_output=True,
            text=True,
        )
    except FileNotFoundError:
        return fail("shellcheck not found in PATH")
    if proc.returncode not in (0, 1):
        sys.stderr.write(proc.stderr or "shellcheck failed\n")
        return 2
    try:
        items = json.loads(proc.stdout or "[]")
    except json.JSONDecodeError as exc:
        return fail(f"invalid shellcheck JSON: {exc}")
    if not isinstance(items, list):
        return fail("shellcheck JSON is not a list")

    findings = []
    for item in items:
        if not isinstance(item, dict) or not isinstance(item.get("file"), str):
            return fail("unexpected shellcheck finding")
        path = os.path.relpath(item["file"], ".").replace(os.sep, "/")
        if path not in files:
            return fail(f"finding outside covered files: {path}")
        code = item.get("code", "?")
        message = item.get("message")
        if not isinstance(message, str) or not message:
            return fail("shellcheck finding without message")
        finding = {
            "path": path,
            "severity": "error",
            "object": f"SC{code}",
            "basis": message,
            "fix": f"按 ShellCheck SC{code} 的建议修复并重新运行检查",
        }
        for key in ("line", "column"):
            value = item.get(key)
            if isinstance(value, int) and value >= 1:
                finding[key] = value
        findings.append(finding)
    findings.sort(key=lambda f: (f["path"], f.get("line", 0), f.get("column", 0), f["object"], f["basis"]))
    if proc.returncode == 1 and not findings:
        return fail("shellcheck exited 1 without findings")
    report = {
        "schema": 1,
        "complete": True,
        "analysis": ANALYSIS,
        "rule": RULE,
        "version": VERSION,
        "tool": TOOL,
        "environment": [],
        "covered": files,
        "total": len(findings),
        "findings": findings,
        "metrics": [],
    }
    sys.stdout.write(json.dumps(report, ensure_ascii=False, separators=(",", ":")) + "\n")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
