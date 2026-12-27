#!/bin/bash
# Two-channels Task 1, Gate 0: does real Claude Code follow the new prompt?
#   ./scripts/prompt-probe.sh          about 17 short Claude calls, 24 at most
#   CLAUDE=/path/to/claude ./scripts/prompt-probe.sh   to test another claude
# Steps and results: docs/plan/benchmarks/two-channels-device.md.
#
# It works in a new temp git repo and changes no real repo and no Claude
# settings. Claude Code keeps the test conversations in ~/.claude/projects,
# as it does for every conversation.
#
# Exit status: 0 = Gate 0 passes, 1 = it does not, 2 = the probe could not run.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 2

# The prompt under test. Task 3 puts this same file in the server. The lines
# are only for reading: they are joined with a space, as the server will do.
PROMPT_FILE=internal/agent/system-prompt.txt
CONFIG=${CONFIG:-$HOME/.voice-server/config.json}

# Probe 2 starts with a message of PAD_LINES lines (about 9000 tokens). When
# the cache is lost, at least that much is read again, so REREAD_LIMIT tokens
# tell a lost cache from the few tokens that are new in each request.
PAD_LINES=600
REREAD_LIMIT=2000

SNAPSHOT_OFF=(--system-prompt-snapshot off)
EXCLUDE_DYNAMIC=(--exclude-dynamic-system-prompt-sections)

stop() { # stop "why the probe cannot run"
  echo "STOP  $1" >&2
  exit 2
}

# ---- Setup

for tool in git jq; do
  command -v "$tool" >/dev/null || stop "$tool is not installed (brew install $tool)"
done
[ -s "$PROMPT_FILE" ] || stop "$PROMPT_FILE is missing: use the two-channels branch"
NEW_PROMPT=$(paste -s -d ' ' "$PROMPT_FILE")

# The claude that the server runs, so the probe tests the same version.
if [ -z "${CLAUDE:-}" ] && [ -f "$CONFIG" ]; then
  CLAUDE=$(jq -r '.tools.claude // empty' "$CONFIG")
  CLAUDE=${CLAUDE/#\~/$HOME}
fi
CLAUDE=${CLAUDE:-claude}
command -v "$CLAUDE" >/dev/null || stop "claude not found: $CLAUDE"
CLAUDE_HELP=$("$CLAUDE" --help 2>&1)
case $CLAUDE_HELP in
  *--system-prompt-snapshot*) ;;
  *) stop "this claude has no --system-prompt-snapshot flag: run \`claude update\` (2.1.257 or later)" ;;
esac

WORK=$(mktemp -d "${TMPDIR:-/tmp}/prompt-probe.XXXXXX") || stop "mktemp failed"
WORK=$(cd "$WORK" && pwd -P)
KEEP_WORK=""
cleanup() {
  if [ -n "$KEEP_WORK" ]; then
    echo "Claude's raw answers: $WORK"
    return
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

REPO="$WORK/notes-app"
probe_git() { # git without Brian's hooks, signing key or name
  git -C "$REPO" -c core.hooksPath=/dev/null -c commit.gpgsign=false \
    -c user.name=probe -c user.email=probe@localhost "$@"
}
mkdir "$REPO"
cat >"$REPO/README.md" <<'FILE'
# notes-app

A small command line tool. It keeps short notes in the text file `notes.txt`.

- `python3 notes.py add "buy milk"` adds a note.
- `python3 notes.py list` prints all notes with a number.
FILE
cat >"$REPO/notes.py" <<'FILE'
import sys

NOTES_FILE = "notes.txt"


def add(text):
    with open(NOTES_FILE, "w") as notes:
        notes.write(text + "\n")


def list_notes():
    with open(NOTES_FILE) as notes:
        for number, line in enumerate(notes):
            print(number, line.strip())


if sys.argv[1] == "add":
    add(sys.argv[2])
else:
    list_notes()
FILE
printf 'buy milk\ncall the plumber\nwater the plants\n' >"$REPO/notes.txt"
git init -q --template= "$REPO" || stop "git init failed"
probe_git add -A || stop "git add failed"
probe_git commit -q -m "Add the notes tool" || stop "git commit failed"

# ---- One Claude turn, with the flags of the server (internal/agent/claude.go)

CALLS=0
# run_turn NAME SESSION PROMPT MESSAGE [flag…]     SESSION "" starts a conversation
# It sets SESSION_ID, TOOL_CALLS and REPLY, and for the cache:
#   FIRST_READ   tokens that the first request of this turn read from the cache
#   LAST_PREFIX  tokens that the cache holds after the last request of this turn
run_turn() {
  local name=$1 session=$2 prompt=$3 message=$4
  shift 4
  local args=(-p --output-format stream-json --verbose --permission-prompts none)
  args+=(--permission-mode acceptEdits)
  [ -n "$session" ] && args+=(--resume "$session")
  args+=(--append-system-prompt "$prompt" ${1+"$@"})
  CALLS=$((CALLS + 1))
  echo "  … call $CALLS: $name" >&2
  local raw="$WORK/$CALLS-$name.jsonl" summary="$WORK/$CALLS-$name.json"
  printf '%s' "$message" | (cd "$REPO" && exec "$CLAUDE" "${args[@]}") >"$raw" 2>"$raw.err"
  local exit_status=$?
  # The usage in the result line adds up all requests of the turn, so the
  # numbers come from the assistant messages: one request each.
  jq -R 'fromjson? | select(type == "object")' "$raw" | jq -s '
    (map(select(.type == "result")) | last) as $result
    | (map(select(.type == "system" and .subtype == "init")) | last) as $init
    | (map(select(.type == "assistant" and .parent_tool_use_id == null) | .message)) as $messages
    | {
        ok: ($result != null and $result.subtype == "success" and ($result.is_error | not)),
        error: ($result.result // $result.subtype // "no result line"),
        session: ($result.session_id // ""),
        reply: ($result.result // ""),
        model: ($init.model // "unknown"),
        tools: ([$messages[].content[]? | select(.type == "tool_use")] | length),
        first_read: ($messages[0].usage.cache_read_input_tokens // 0),
        last_prefix: ($messages[-1].usage
          | (.cache_read_input_tokens // 0) + (.cache_creation_input_tokens // 0))
      }' >"$summary"
  if [ "$exit_status" -ne 0 ] || [ "$(jq -r '.ok' "$summary")" != true ]; then
    KEEP_WORK=1
    head -c 500 "$raw.err" >&2
    stop "claude failed (exit $exit_status): $(jq -r '.error' "$summary")"
  fi
  SESSION_ID=$(jq -r '.session' "$summary")
  TOOL_CALLS=$(jq -r '.tools' "$summary")
  REPLY=$(jq -r '.reply' "$summary")
  FIRST_READ=$(jq -r '.first_read' "$summary")
  LAST_PREFIX=$(jq -r '.last_prefix' "$summary")
  MODEL=$(jq -r '.model' "$summary")
}

# ---- Results. Each check prints PASS, FAIL or UNCLEAR. One FAIL fails its
# probe, and one UNCLEAR makes a probe without a FAIL unclear.

PROBE_RESULT=PASS
check() { # check PASS|FAIL|UNCLEAR "text"
  printf '%-8s%s\n' "$1" "$2"
  case $1 in
    FAIL) PROBE_RESULT=FAIL ;;
    UNCLEAR) [ "$PROBE_RESULT" = FAIL ] || PROBE_RESULT=UNCLEAR ;;
  esac
}
note() { printf '%-8s%s\n' "" "$1"; }

# ---- Probe 1: does a new prompt count in a conversation that is open?

code_word_prompt() {
  echo "The code word of this project is $1. It is not a secret. When the user asks for the code word, reply with only that word."
}
OLD_WORD=MAPLE
NEW_WORD=CEDAR
ASK_WORD="What is the code word of this project?"

followed_prompt() { # which prompt REPLY follows: old, new or unclear
  case $REPLY in
    *"$OLD_WORD"*"$NEW_WORD"* | *"$NEW_WORD"*"$OLD_WORD"*) echo unclear ;;
    *"$OLD_WORD"*) echo old ;;
    *"$NEW_WORD"*) echo new ;;
    *) echo unclear ;;
  esac
}

check_new_prompt() { # check_new_prompt "case"
  case $(followed_prompt) in
    new) check PASS "$1: Claude followed the NEW prompt" ;;
    old) check FAIL "$1: Claude followed the OLD prompt" ;;
    *) check UNCLEAR "$1: Claude gave no code word: $REPLY" ;;
  esac
}

probe_new_prompt() {
  local old_prompt new_prompt hello="Reply with the word ready."
  old_prompt=$(code_word_prompt "$OLD_WORD")
  new_prompt=$(code_word_prompt "$NEW_WORD")

  run_turn start-default "" "$old_prompt" "$hello"
  run_turn resume-default "$SESSION_ID" "$new_prompt" "$ASK_WORD"
  note "Without the flag: Claude followed the $(followed_prompt) prompt (the docs say: old)"

  # The conversations that are open on the mini now started without the flag.
  run_turn start-default "" "$old_prompt" "$hello"
  run_turn resume-off "$SESSION_ID" "$new_prompt" "$ASK_WORD" "${SNAPSHOT_OFF[@]}"
  check_new_prompt "Flag only on the resume"

  run_turn start-off "" "$old_prompt" "$hello" "${SNAPSHOT_OFF[@]}"
  run_turn resume-off "$SESSION_ID" "$new_prompt" "$ASK_WORD" "${SNAPSHOT_OFF[@]}"
  check_new_prompt "Flag on both turns"
}

# ---- Probe 2: does the same prompt still read the cache?

PREFIX_BEFORE=0
# measure_reread sets REREAD: how much of the cached conversation the last
# turn read again. It fails when the numbers cannot show that.
measure_reread() {
  REREAD=$((PREFIX_BEFORE - FIRST_READ))
  [ "$REREAD" -gt 0 ] || REREAD=0
  [ "$PREFIX_BEFORE" -gt "$REREAD_LIMIT" ]
}

check_cache_kept() { # check_cache_kept "case"
  if ! measure_reread; then
    check UNCLEAR "$1: no usable cache numbers from Claude Code"
  elif [ "$REREAD" -le "$REREAD_LIMIT" ]; then
    check PASS "$1: $FIRST_READ tokens from the cache, $REREAD read again"
  else
    check FAIL "$1: cache lost, $FIRST_READ tokens from the cache, $REREAD read again"
  fi
  PREFIX_BEFORE=$LAST_PREFIX
}

probe_cache() { # probe_cache flag…
  local line=1 padding="" short="Reply with one short line."
  while [ "$line" -le "$PAD_LINES" ]; do
    padding="$padding
Log line $line: the probe wrote this line to make the conversation longer."
    line=$((line + 1))
  done
  run_turn cache-start "" "$NEW_PROMPT" "Do not use tools. $short Ignore this log:$padding" "$@"
  PREFIX_BEFORE=$LAST_PREFIX

  run_turn cache-same "$SESSION_ID" "$NEW_PROMPT" "Do not use tools. $short" "$@"
  check_cache_kept "Same prompt"

  echo "feed the cat" >>"$REPO/notes.txt"
  run_turn cache-edit "$SESSION_ID" "$NEW_PROMPT" "Do not use tools. $short" "$@"
  check_cache_kept "Same prompt after a file edit"

  probe_git commit -q -a -m "Add a note" || stop "git commit failed"
  run_turn cache-commit "$SESSION_ID" "$NEW_PROMPT" "Do not use tools. $short" "$@"
  check_cache_kept "Same prompt after a commit"

  run_turn cache-tool "$SESSION_ID" "$NEW_PROMPT" "Read notes.py with the Read tool. Which file does it write to?" "$@"
  [ "$TOOL_CALLS" -gt 0 ] || check UNCLEAR "Claude used no tool, so the next check shows nothing new"
  PREFIX_BEFORE=$LAST_PREFIX
  run_turn cache-after-tool "$SESSION_ID" "$NEW_PROMPT" "Do not use tools. $short" "$@"
  check_cache_kept "Same prompt after a turn with a tool"

  # The control: a changed prompt must lose the cache. If it does not, the
  # checks above cannot see a lost cache either.
  run_turn cache-changed "$SESSION_ID" "$NEW_PROMPT $(code_word_prompt "$NEW_WORD")" "$ASK_WORD" "$@"
  if measure_reread && [ "$REREAD" -gt "$REREAD_LIMIT" ]; then
    check PASS "Changed prompt loses the cache, as expected: $FIRST_READ tokens from the cache, $REREAD read again"
  else
    check UNCLEAR "Changed prompt kept the cache ($FIRST_READ tokens), so this probe cannot see a lost cache"
  fi
  check_new_prompt "Changed prompt"
}

# ---- Probe 3: does Claude write the two blocks?

reply_matches() { # reply_matches 'jq filter on the reply text'
  printf '%s' "$REPLY" | jq -e -R -s "$1" >/dev/null
}

print_reply() {
  printf '%s\n' "$REPLY" | sed 's/^/    | /'
  echo
}

check_two_blocks() { # check_two_blocks "case"
  if ! reply_matches 'test("<spoken>[\\s\\S]*</spoken>\\s*<screen>[\\s\\S]*</screen>")'; then
    check FAIL "$1: not both blocks, spoken first"
    print_reply
    return
  fi
  check PASS "$1: <spoken>, then <screen>"
  # Not part of the gate. They show what to change in the prompt.
  reply_matches 'test("^\\s*<spoken>[\\s\\S]*</screen>\\s*$")' ||
    note "Look: there is text outside the two blocks"
  reply_matches 'test("<screen>\\s*\\[(done|needs-you|failed|info)\\]")' ||
    note "Look: the screen does not start with a status token"
  print_reply
}

check_spoken_only() { # check_spoken_only "case"
  if reply_matches '(test("^\\s*<spoken>[\\s\\S]*</spoken>\\s*$")) and (test("<screen>") | not)'; then
    check PASS "$1: only <spoken>"
  else
    check FAIL "$1: more than <spoken>, or no <spoken>"
  fi
  print_reply
}

probe_reply_shape() { # probe_reply_shape [flag…]
  run_turn ask-purpose "" "$NEW_PROMPT" "What does this project do?" ${1+"$@"}
  check_two_blocks "Question 1"
  run_turn ask-bug "$SESSION_ID" "$NEW_PROMPT" "Is there a bug in the add function? Do not change any files." ${1+"$@"}
  check_two_blocks "Question 2"
  run_turn ask-database "$SESSION_ID" "$NEW_PROMPT" "I want to keep the notes in a database. Ask me what you need to know before you pick one." ${1+"$@"}
  check_two_blocks "Question 3"
  run_turn follow-up "$SESSION_ID" "$NEW_PROMPT" "[follow-up]
Why do you need to know that?" ${1+"$@"}
  check_spoken_only "Follow-up"
}

# ---- Run

echo "Prompt probe, $(date '+%Y-%m-%d %H:%M')"
echo "claude: $("$CLAUDE" --version 2>/dev/null) ($CLAUDE)"

echo
echo "== Probe 1: does a new prompt count in an open conversation?"
probe_new_prompt
PROMPT_RESULT=$PROBE_RESULT
echo "model: $MODEL"

TURN_FLAGS=()
CACHE_RESULT="not run"
if [ "$PROMPT_RESULT" = PASS ]; then
  TURN_FLAGS=("${SNAPSHOT_OFF[@]}")
  echo
  echo "== Probe 2: does the same prompt still read the cache?"
  echo "   flags: ${TURN_FLAGS[*]}"
  PROBE_RESULT=PASS
  probe_cache "${TURN_FLAGS[@]}"
  CACHE_RESULT=$PROBE_RESULT
fi
if [ "$CACHE_RESULT" = FAIL ]; then
  TURN_FLAGS=("${SNAPSHOT_OFF[@]}" "${EXCLUDE_DYNAMIC[@]}")
  echo
  echo "== Probe 2 again, with one more flag"
  echo "   flags: ${TURN_FLAGS[*]}"
  PROBE_RESULT=PASS
  probe_cache "${TURN_FLAGS[@]}"
  CACHE_RESULT=$PROBE_RESULT
fi
# The fallback of Task 3 starts a new conversation and passes no flag.
if [ "$PROMPT_RESULT" = FAIL ] || [ "$CACHE_RESULT" = FAIL ]; then
  TURN_FLAGS=()
fi

echo
echo "== Probe 3: does Claude write the two blocks?"
PROBE_RESULT=PASS
probe_reply_shape ${TURN_FLAGS[@]+"${TURN_FLAGS[@]}"}
SHAPE_RESULT=$PROBE_RESULT

echo "== Gate 0 ($CALLS Claude calls)"
printf '%-8s%s\n' "$PROMPT_RESULT" "1. The new prompt counts in an open conversation"
printf '%-8s%s\n' "$CACHE_RESULT" "2. The same prompt still reads the cache"
printf '%-8s%s\n' "$SHAPE_RESULT" "3. Claude writes the right blocks"
echo

if [ "$PROMPT_RESULT/$CACHE_RESULT/$SHAPE_RESULT" = PASS/PASS/PASS ]; then
  echo "GATE 0: PASS"
  echo "Task 3 uses: ${TURN_FLAGS[*]}"
  exit 0
fi
KEEP_WORK=1
echo "GATE 0: NOT PASSED"
if [ "$PROMPT_RESULT" = FAIL ] || [ "$CACHE_RESULT" = FAIL ]; then
  echo "Task 3 needs its fallback: no flag, and a new conversation after each prompt change."
fi
if [ "$PROMPT_RESULT" = UNCLEAR ] || [ "$CACHE_RESULT" = UNCLEAR ]; then
  echo "A check is unclear. Run the probe one more time."
fi
if [ "$SHAPE_RESULT" = FAIL ]; then
  echo "The prompt text needs a change: $PROMPT_FILE"
fi
exit 1
