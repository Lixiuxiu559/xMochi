#!/bin/sh
# xMochi quickstart demo for macOS and Linux.
# Creates an isolated temporary workspace with its own HOME/state/cache, runs
# real local checks with the installed xmochi binary, asserts the expected
# executed/reused/violation/fixed results, and removes the temporary workspace.
# Usage: sh examples/quickstart.sh
# Set XMOCHI_DEMO_KEEP=1 to keep the temporary workspace for inspection.
set -eu
umask 077

if ! command -v xmochi >/dev/null 2>&1; then
  printf 'error: xmochi was not found in PATH; install it first and reopen the terminal or update PATH.\n' >&2
  exit 1
fi
XMOCHI_CMD=$(command -v xmochi)
case "$XMOCHI_CMD" in
  */*) ;;
  *) printf 'error: cannot resolve xmochi executable path: %s\n' "$XMOCHI_CMD" >&2; exit 1 ;;
esac
XMOCHI_DIR=$(CDPATH= cd "$(dirname "$XMOCHI_CMD")" && pwd -P)
XMOCHI_BIN="$XMOCHI_DIR/$(basename "$XMOCHI_CMD")"
if [ ! -x "$XMOCHI_BIN" ]; then
  printf 'error: xmochi is not executable: %s\n' "$XMOCHI_BIN" >&2
  exit 1
fi

case "$(uname -s)" in
  Darwin|Linux) ;;
  *)
    printf 'error: this quickstart supports macOS and Linux; on Windows use examples/quickstart.ps1 in PowerShell.\n' >&2
    exit 1
    ;;
esac

DEMO_TMP_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/xmochi-quickstart.XXXXXX")
cleanup() {
  status=$?
  if [ "${XMOCHI_DEMO_KEEP:-0}" = "1" ]; then
    printf 'kept demo workspace: %s\n' "$DEMO_TMP_ROOT" >&2
    exit "$status"
  fi
  chmod -R u+w "$DEMO_TMP_ROOT" 2>/dev/null || true
  if ! rm -rf "$DEMO_TMP_ROOT"; then
    printf 'warning: could not fully remove %s\n' "$DEMO_TMP_ROOT" >&2
    [ "$status" -eq 0 ] && status=1
  fi
  exit "$status"
}
trap cleanup 0
trap 'exit 130' INT
trap 'exit 143' TERM

DEMO_HOME="$DEMO_TMP_ROOT/home"
DEMO_XDG_CONFIG="$DEMO_TMP_ROOT/xdg-config"
DEMO_XDG_CACHE="$DEMO_TMP_ROOT/xdg-cache"
DEMO_TMPDIR="$DEMO_TMP_ROOT/tmp"
DEMO_PROJECT="$DEMO_TMP_ROOT/project"
mkdir -p "$DEMO_HOME" "$DEMO_XDG_CONFIG" "$DEMO_XDG_CACHE" "$DEMO_TMPDIR" \
  "$DEMO_PROJECT/src" "$DEMO_PROJECT/rules" "$DEMO_PROJECT/tools" "$DEMO_PROJECT/.xmochi"

# Run xmochi with an isolated user environment; the real HOME/XDG/TMPDIR are untouched.
run_xmochi() {
  env HOME="$DEMO_HOME" \
    XDG_CONFIG_HOME="$DEMO_XDG_CONFIG" \
    XDG_CACHE_HOME="$DEMO_XDG_CACHE" \
    TMPDIR="$DEMO_TMPDIR" \
    XMOCHI_NO_UPDATE_CHECK=1 \
    "$XMOCHI_BIN" "$@"
}

fail() {
  printf 'quickstart assertion failed: %s\n' "$*" >&2
  exit 1
}
require_json() {
  printf '%s' "$1" | grep -Fq "$2" || fail "$3"
}
json_run_id() {
  printf '%s' "$1" | sed -n 's/.*"run":"\([^"]*\)".*/\1/p'
}
json_receipt() {
  printf '%s' "$1" | sed -n 's/.*"receipt":"\([^"]*\)".*/\1/p'
}
json_top_reasons() {
  printf '%s' "$1" | sed -n 's/.*"reasons":\(\[[^]]*\]\),"remote":.*/\1/p'
}
json_issue_location() {
  printf '%s' "$1" | sed -n 's/.*"path":"\([^"]*\)","line":\([0-9]*\),"column":\([0-9]*\).*/\1:\2:\3/p'
}

DEMO_PROJECT_REAL=$(CDPATH= cd "$DEMO_PROJECT" && pwd -P)
printf 'order 1001: paid=true\naction: apply discount\n' > "$DEMO_PROJECT/src/order.txt"
printf '# refund-guard\nLines containing refund(order) must be guarded by a paid-order check.\n' > "$DEMO_PROJECT/rules/rule.txt"
cat > "$DEMO_PROJECT/tools/check.sh" <<'TOOL'
#!/bin/sh
set -eu
if grep -qF 'refund(order)' src/order.txt; then
  line=$(grep -nF 'refund(order)' src/order.txt | head -n 1 | cut -d: -f1)
  finding=$(printf '{"path":"src/order.txt","line":%s,"column":1,"severity":"error","object":"Order.refund()","anchor":"refund(order)","context":"unconditional","syntaxEvidence":true,"basis":"refund(order) without a paid guard","fix":"guard the refund with a paid-order check or remove the call"}' "$line")
  printf '{"schema":1,"complete":true,"analysis":"Text","rule":"refund-guard","version":"1","tool":"demo-check@1","environment":[],"covered":["src/order.txt"],"total":1,"findings":[%s],"metrics":[]}\n' "$finding"
  exit 1
fi
printf '{"schema":1,"complete":true,"analysis":"Text","rule":"refund-guard","version":"1","tool":"demo-check@1","environment":[],"covered":["src/order.txt"],"total":0,"findings":[],"metrics":[]}\n'
TOOL
chmod 755 "$DEMO_PROJECT/tools/check.sh"
cat > "$DEMO_PROJECT/.xmochi/project.json" <<'JSON'
{
  "schema": 1,
  "project": "demo",
  "target": null,
  "modules": [{"id": "root", "root": ".", "dependsOn": []}],
  "checks": [{
    "id": "refund-guard",
    "module": "root",
    "analysis": "Text",
    "rule": "refund-guard",
    "version": "1",
    "source": "rules/rule.txt",
    "required": true,
    "scope": ["src"],
    "argv": ["sh", "tools/check.sh"],
    "inputs": ["rules/rule.txt", "tools/check.sh"],
    "report": "json-v1",
    "tests": false,
    "findingExits": [1],
    "severity": "error",
    "timeoutSeconds": 30
  }]
}
JSON

if command -v sha256sum >/dev/null 2>&1; then
  RULE_DIGEST=$(sha256sum "$DEMO_PROJECT/rules/rule.txt" | awk '{print $1}')
else
  RULE_DIGEST=$(shasum -a 256 "$DEMO_PROJECT/rules/rule.txt" | awk '{print $1}')
fi

ESCAPED_ROOT=$(XMOCHI_DEMO_ROOT="$DEMO_PROJECT_REAL" awk 'BEGIN {
  s = ENVIRON["XMOCHI_DEMO_ROOT"]
  for (i = 1; i <= length(s); i++) {
    c = substr(s, i, 1)
    if (c == "\\") printf "%s", "\\\\"
    else if (c == "\"") printf "%s", "\\\""
    else if (c == "\t") printf "%s", "\\t"
    else if (c == "\r") printf "%s", "\\r"
    else if (c == "\n") printf "%s", "\\n"
    else printf "%s", c
  }
}')
case "$(uname -s)" in
  Darwin) STATE="$DEMO_HOME/Library/Application Support/xmochi" ;;
  *) STATE="$DEMO_XDG_CONFIG/xmochi" ;;
esac
mkdir -p "$STATE/registry/demo"
chmod 700 "$DEMO_HOME" "$STATE" "$STATE/registry" "$STATE/registry/demo"
cat > "$STATE/trust.json" <<JSON
{
  "schema": 1,
  "projects": {
    "demo": {
      "root": "$ESCAPED_ROOT",
      "producer": "local-demo",
      "profile": "demo-v1",
      "identityVersion": "1",
      "checks": {
        "refund-guard": {
          "argv": ["sh", "tools/check.sh"],
          "tool": "demo-check@1",
          "adapter": "json@1",
          "ruleDigest": "$RULE_DIGEST"
        }
      }
    }
  }
}
JSON
printf '%s\n' '{"schema":1,"project":"demo","producer":"local-demo","generation":1,"enabled":true,"checks":["refund-guard"],"profile":"demo-v1","maxAgeSeconds":3600,"revokedRuns":[]}' > "$STATE/registry/demo/local-demo.json"
chmod 600 "$STATE/trust.json" "$STATE/registry/demo/local-demo.json"
cd "$DEMO_PROJECT"

printf '%s\n' "$(run_xmochi version)"

# 1. First clean check: actually executes the trusted tool.
set +e
CHECK1=$(run_xmochi --json check --full)
CODE1=$?
set -e
[ "$CODE1" -eq 0 ] || fail "clean check exit=$CODE1 expected 0; output=$CHECK1"
require_json "$CHECK1" '"status":"pass"' "clean check status is not pass"
require_json "$CHECK1" '"exit":0' "clean check JSON exit is not 0"
require_json "$CHECK1" '"state":"clean"' "clean check item state is not clean"
require_json "$CHECK1" '"source":"executed"' "clean check did not execute the tool"
require_json "$CHECK1" '"childExit":0' "clean check childExit is not 0"
RUN1=$(json_run_id "$CHECK1")
[ -n "$RUN1" ] || fail "could not read run id from clean check"
printf '1. clean check: exit=%s status=pass source=executed childExit=0 run=%s\n' "$CODE1" "$RUN1"

# 2. Same input again: the sealed receipt is legally reused and the tool is not restarted.
set +e
CHECK2=$(run_xmochi --json check --full)
CODE2=$?
set -e
[ "$CODE2" -eq 0 ] || fail "reuse check exit=$CODE2 expected 0; output=$CHECK2"
require_json "$CHECK2" '"status":"pass"' "reuse check status is not pass"
require_json "$CHECK2" '"exit":0' "reuse check JSON exit is not 0"
require_json "$CHECK2" '"state":"clean"' "reuse check item state is not clean"
require_json "$CHECK2" '"source":"reused"' "same-input check was not reused"
require_json "$CHECK2" '"receipt":"' "reused check has no receipt reference"
RECEIPT2=$(json_receipt "$CHECK2")
[ -n "$RECEIPT2" ] || fail "could not read receipt from reuse check"
printf '2. same input again: exit=%s status=pass source=reused receipt=%s\n' "$CODE2" "$RECEIPT2"

# 3. Add a real violation: the tool executes and exits 1; result is violation/new_error.
printf 'refund(order)\n' >> "$DEMO_PROJECT/src/order.txt"
set +e
CHECK3=$(run_xmochi --json check --full)
CODE3=$?
set -e
[ "$CODE3" -eq 1 ] || fail "violation check exit=$CODE3 expected 1; output=$CHECK3"
require_json "$CHECK3" '"status":"violation"' "violation check status is not violation"
require_json "$CHECK3" '"exit":1' "violation check JSON exit is not 1"
require_json "$CHECK3" '"reasons":["new_error"]' "violation check reasons are not new_error"
require_json "$CHECK3" '"state":"findings"' "violation item state is not findings"
require_json "$CHECK3" '"source":"executed"' "violation check did not execute the tool"
require_json "$CHECK3" '"childExit":1' "violation childExit is not 1"
require_json "$CHECK3" '"reason":"new_error"' "violation item reason is not new_error"
require_json "$CHECK3" '"counts":{"existing":0,"new":1,"fixed":0,"uncertain":0}' "violation counts are unexpected"
ISSUE3=$(json_issue_location "$CHECK3")
[ "$ISSUE3" = "src/order.txt:3:1" ] || fail "violation location=$ISSUE3 expected src/order.txt:3:1"
printf '3. violation check: exit=%s status=violation reasons=%s source=executed childExit=1 issue=%s new=1\n' "$CODE3" "$(json_top_reasons "$CHECK3")" "$ISSUE3"

# 4. Fix the violation with a changed safe sample (order 1002), then recheck the
#    original run so a new logical input is actually executed rather than reused.
printf 'order 1002: paid=true\naction: apply discount\n' > "$DEMO_PROJECT/src/order.txt"
set +e
CHECK4=$(run_xmochi --json check --recheck "$RUN1")
CODE4=$?
set -e
[ "$CODE4" -eq 0 ] || fail "fixed recheck exit=$CODE4 expected 0; output=$CHECK4"
require_json "$CHECK4" '"status":"pass"' "fixed recheck status is not pass"
require_json "$CHECK4" '"exit":0' "fixed recheck JSON exit is not 0"
require_json "$CHECK4" '"state":"clean"' "fixed recheck item state is not clean"
require_json "$CHECK4" '"source":"executed"' "fixed recheck did not execute the tool"
require_json "$CHECK4" '"childExit":0' "fixed recheck childExit is not 0"
printf '4. fixed recheck: exit=%s status=pass source=executed childExit=0\n' "$CODE4"

printf 'quickstart passed: clean=executed, same-input=reused, violation=executed, fixed=executed\n'
