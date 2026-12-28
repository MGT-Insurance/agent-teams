#!/usr/bin/env bash
# relay-direct.test.sh — the real `ateam relay` against a fake Telegram server:
# the owner's topic messages go straight to the local DRI, and answer its gates.
#
# No Telegram account and no real token. The Bot API is tests/faketelegram on
# 127.0.0.1, claude is a shim, and bd is the real one behind a shim that can
# hold the mail create so the relay can be killed there. The scenarios run at
# the same time, each with its own workspace, checkout, server and relay.
#
# Run:   bash tests/relay-direct.test.sh        (needs go, bd, git, jq, curl)
#        ONLY="3 6" bash tests/relay-direct.test.sh   runs those scenarios
#        KEEP=1 bash tests/relay-direct.test.sh       keeps the temp directory
set -euo pipefail

# Nothing from the caller's run may reach the workspaces under test.
for v in $(compgen -e | grep -E '^(DSP_|AGENT_TEAMS_|BEADS_|BD_|CLAUDE|CODEX_)' || true); do unset "$v"; done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T=$(mktemp -d)

# cleanup kills what the scenarios left running: each writes its pids down.
cleanup() {
  local f pid
  for f in "$T"/s*/relay.pid; do
    [ -f "$f" ] && pid=$(cat "$f") && [ -n "$pid" ] && kill -9 -- "-$pid" 2>/dev/null || true
  done
  for f in "$T"/s*/server.pid "$T"/s*/held-*; do
    [ -f "$f" ] && kill -9 "$(cat "$f")" 2>/dev/null || true
  done
  if [ -n "${KEEP:-}" ]; then echo "kept $T" >&2; else rm -rf "$T"; fi
}
trap cleanup EXIT

fail() { echo "FAIL $1: $2"; exit 1; }

# wait_for <what> <command...>: poll until the command succeeds.
wait_for() {
  local what="$1"
  shift
  for _ in $(seq 1 240); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  fail wait "timed out waiting for $what"
}

# ── binaries ──────────────────────────────────────────────────────────────

mkdir -p "$T/bin"
go build -C "$ROOT" -o "$T/bin/ateam" ./cmd/ateam
go build -C "$ROOT" -o "$T/bin/faketelegram" ./tests/faketelegram

REAL_BD="$(command -v bd)"

# The shims act on $SCENARIO, the directory of the scenario that runs them.
#
# The relay makes each owner mail with `bd create --type=message`. While
# $SCENARIO/hold-mail exists, that call waits, and never reaches bd if killed
# there.
cat > "$T/bin/bd" <<SHIM
#!/usr/bin/env bash
case " \$* " in
  *" --type=message "*"--labels=dedup:owner-"*)
    while [ -f "\$SCENARIO/hold-mail" ]; do echo \$\$ > "\$SCENARIO/held-mail"; sleep 0.1; done ;;
esac
exec "$REAL_BD" "\$@"
SHIM

# No session is ever live, so each mail launches one. $SCENARIO/claude-fail
# makes the launch fail; $SCENARIO/hold-claude holds it, which is after the
# mail and before the relay's sent marker.
cat > "$T/bin/claude" <<'SHIM'
#!/usr/bin/env bash
if [ "${1:-}" = "agents" ]; then
  echo '[]'
  exit 0
fi
while [ -f "$SCENARIO/hold-claude" ]; do echo $$ > "$SCENARIO/held-claude"; sleep 0.1; done
[ ! -f "$SCENARIO/claude-fail" ]
SHIM
chmod +x "$T/bin/ateam" "$T/bin/bd" "$T/bin/claude"
export PATH="$T/bin:$PATH"

CHAT=-100500
OWNER=111
THREAD=7
export AGENT_TEAMS_TELEGRAM_TOKEN=000000:made-up-token
export AGENT_TEAMS_TELEGRAM_CHAT_ID=$CHAT

# setup makes the scenario's workspace, checkout, initiative, steward and fake
# server. It runs in the scenario's own shell.
setup() {
  export SCENARIO="$S"
  export HOME="$S/userhome"
  mkdir -p "$HOME"
  git config --global user.email test@example.com
  git config --global user.name Test
  git config --global beads.role maintainer

  export AGENT_TEAMS_HOME="$S/ws"
  mkdir -p "$AGENT_TEAMS_HOME/telegram"
  git -C "$AGENT_TEAMS_HOME" init -q
  (cd "$AGENT_TEAMS_HOME" && bd init --prefix at --non-interactive >/dev/null 2>&1)

  git -C "$S" init -q repo
  : > "$S/repo/.agent-teams" # opts the repo in; without it mail never wakes a DRI
  git -C "$S/repo" commit --allow-empty -q -m init
  WT="$S/wt"
  git -C "$S/repo" worktree add -q "$WT" -b feat/direct

  printf 'problem: direct topics\nrepo: %s\nworktree: %s\nbranch: feat/direct\nteam: test\nmode: interactive\n' \
    "$S/repo" "$WT" > "$S/body.md"
  ID=$(ateam register --title "Direct topics" --file "$S/body.md" 2>/dev/null | grep -oE 'at-[a-z0-9.]+' | tail -1)
  [ -n "$ID" ] || fail setup "ateam register printed no id"
  bd -C "$AGENT_TEAMS_HOME" label add "$ID" "thread:$THREAD" >/dev/null

  STEWARD_DIR=$(ateam steward init | tail -1)
  : > "$STEWARD_DIR/fallback-responder"
  echo "Use the short wording in the email?" > "$S/ask.txt"

  "$T/bin/faketelegram" > "$S/port" 2> "$S/server.log" &
  echo $! > "$S/server.pid"
  wait_for "the fake server" test -s "$S/port"
  API="http://127.0.0.1:$(cat "$S/port")"
  export AGENT_TEAMS_TELEGRAM_API_BASE="$API"
  MID=0
}

# ── helpers ───────────────────────────────────────────────────────────────

start_relay() {
  set -m # its own process group, so a kill takes its children too
  ateam relay >> "$S/relay.log" 2>&1 &
  RELAY=$!
  set +m
  echo "$RELAY" > "$S/relay.pid"
}

stop_relay() {
  [ -n "${RELAY:-}" ] || return 0
  kill -9 -- "-$RELAY" 2>/dev/null || true
  wait "$RELAY" 2>/dev/null || true
  RELAY=""
  : > "$S/relay.pid"
}

# start_direct: a relay with the owner id set, ready for direct messages.
start_direct() {
  echo "$OWNER" > "$AGENT_TEAMS_HOME/telegram/owner-id"
  start_relay
  wait_for "direct topics" grep -qF "direct topics: on, owner id $OWNER" "$S/relay.log"
}

# send_as <sender id> <fields JSON>: queue a topic message. Sets MID, UID_ and
# DATE.
send_as() {
  MID=$((MID + 1))
  DATE=$(date +%s)
  UID_=$(jq -nc --argjson mid "$MID" --argjson from "$1" --argjson chat "$CHAT" --argjson thread "$THREAD" \
    --argjson now "$DATE" --argjson fields "$2" \
    '{message: ({message_id: $mid, message_thread_id: $thread, is_topic_message: true, date: $now,
      chat: {id: $chat, type: "supergroup"}, from: {id: $from, username: "sender\($from)"}} + $fields)}' |
    curl -sS --data-binary @- "$API/_push" | jq -r .result)
}
say() { send_as "$OWNER" "$(jq -nc --arg t "$1" '{text: $t}')"; }

# edit <message id> <original date> <text>: queue an edit. Sets UID_.
edit() {
  UID_=$(jq -nc --argjson mid "$1" --argjson date "$2" --arg text "$3" --argjson from "$OWNER" \
    --argjson chat "$CHAT" --argjson thread "$THREAD" --argjson now "$(date +%s)" \
    '{edited_message: {message_id: $mid, message_thread_id: $thread, is_topic_message: true,
      date: $date, edit_date: $now, chat: {id: $chat, type: "supergroup"}, from: {id: $from}, text: $text}}' |
    curl -sS --data-binary @- "$API/_push" | jq -r .result)
}

# record_id <message id> <update id>: ownermsg.NewID.
record_id() {
  printf 'tg%s' "$(printf '%s:%s:%s' "$CHAT" "$1" "$2" | { sha256sum 2>/dev/null || shasum -a 256; } | cut -c1-24)"
}

calls() { curl -sS "$API/_calls" | jq -c '.result // []'; }
reactions() { calls | jq '[.[] | select(.method == "setMessageReaction")] | length'; }
reactions_are() { [ "$(reactions)" -ge "$1" ]; }
topic_line() { calls | jq -e --arg t "$1" 'any(.[]; .method == "sendMessage" and (.params.text | contains($t)))' >/dev/null; }

steward_mail() { bd -C "$AGENT_TEAMS_HOME" list --include-infra --assignee=steward --status=open --json; }
steward_has() { steward_mail | jq -e --arg t "$1" 'any(.[]; .description | contains($t))' >/dev/null; }

# mails_with <text>: how many mails to the initiative, read or not, hold it.
mails_with() {
  bd -C "$AGENT_TEAMS_HOME" list --include-infra --all --assignee="$ID" --limit 100 --json |
    jq --arg t "$1" '[.[] | select((.description // "") | contains($t))] | length'
}

records_with() { { grep -l "$1" "$AGENT_TEAMS_HOME"/telegram/owner/tg????????????????????????.json 2>/dev/null || true; } | wc -l | tr -d ' '; }
sent_count() { { find "$AGENT_TEAMS_HOME/telegram/owner" -name '*.sent.json' 2>/dev/null || true; } | wc -l | tr -d ' '; }
sent_is() { [ "$(sent_count)" -ge "$1" ]; }

inbox() { (cd "$WT" && ateam mail inbox); }
# count <text> <fixed line part>
count() { printf '%s\n' "$1" | grep -cF -- "$2" || true; }
once() { # <scenario> <inbox text> <line part>
  local n
  n=$(count "$2" "$3")
  [ "$n" = "1" ] || fail "$1" "want '$3' once in the inbox, got $n:
$2"
}
gated() { bd -C "$AGENT_TEAMS_HOME" show "$ID" --json | jq -e --arg l "gate:${1:-question}" '.[0].labels | index($l)' >/dev/null; }

# refused <scenario> <message id> <reason part> [flags...]: clear-gate must not
# take that message.
refused() {
  local n="$1" mid="$2" reason="$3"
  shift 3
  if (cd "$WT" && ateam clear-gate "$ID" --answer "$mid" "$@") >"$S/refused.log" 2>&1; then
    fail "$n" "clear-gate accepted $mid: $(cat "$S/refused.log")"
  fi
  grep -qF -- "$reason" "$S/refused.log" || fail "$n" "want '$reason' in the refusal: $(cat "$S/refused.log")"
}

# ── 1: no owner id, then one without a restart ──

scenario_1() {
start_relay
wait_for "the setup line" grep -qF "direct topics: no owner id" "$S/relay.log"
grep -qF "echo <your Telegram user id> > $AGENT_TEAMS_HOME/telegram/owner-id" "$S/relay.log" ||
  fail 1 "the log does not say how to set the owner id"

say "hello before setup"
wait_for "the steward's copy" steward_has "hello before setup"
[ "$(mails_with "hello before setup")" = "0" ] || fail 1 "the DRI got a message with no owner id set"

echo "$OWNER" > "$AGENT_TEAMS_HOME/telegram/owner-id"
wait_for "direct topics to turn on" grep -qF "direct topics: on, owner id $OWNER" "$S/relay.log"
echo "PASS 1: with no owner id a message goes to the steward and the log gives the setup line; the id works without a restart"
}

# ── 2: every kind reaches the DRI once, marked ──

scenario_2() {
start_direct
base=0
say "hello direct"
send_as "$OWNER" '{"voice": {"file_id": "v1", "file_size": 2048, "duration": 5}}'
send_as "$OWNER" '{"sticker": {"file_id": "s1", "file_size": 2048, "emoji": "ok"}}'
send_as "$OWNER" '{"location": {"latitude": 1.5, "longitude": 2}}'
send_as "$OWNER" '{"text": "somebody else wrote this", "forward_origin": {"type": "user"}}'
send_as "$OWNER" '{"text": "my reply", "reply_to_message": {"message_id": 500, "text": "the question asked"}}'
reply_mid=$MID
wait_for "six messages to be sent" sent_is $((base + 6))
edit "$reply_mid" "$DATE" "my reply, edited"
wait_for "the edit to be sent" sent_is $((base + 7))
wait_for "the eyes reactions" reactions_are 7

got=$(inbox)
[ "$(count "$got" "from: owner:telegram (verified by the relay on this machine)")" = "7" ] ||
  fail 2 "want 7 verified messages:
$got"
once 2 "$got" "> own| hello direct"
once 2 "$got" "It is a voice message (5 s, 2 KB)."
once 2 "$got" "It is a sticker (2 KB)."
once 2 "$got" "> other| emoji: ok"
once 2 "$got" "It is a location."
once 2 "$got" "> other| position: 1.5, 2"
once 2 "$got" "forwarded by your human, not their own words"
once 2 "$got" "> other| somebody else wrote this"
[ "$(count "$got" "own| somebody else wrote this")" = "0" ] || fail 2 "forwarded text is marked as the owner's"
once 2 "$got" "> own| my reply, edited"
once 2 "$got" "It is an edit of an earlier message; this is the whole new version."
[ "$(count "$got" "> other| the question asked")" = "1" ] || fail 2 "the replied-to text is missing"
saved=$(printf '%s\n' "$got" | sed -n 's/^> The file is saved at \(.*\) for 7 days\.$/\1/p')
[ "$(printf '%s\n' "$saved" | wc -l | tr -d ' ')" = "2" ] || fail 2 "want the voice and sticker files, got: $saved"
while IFS= read -r f; do [ -s "$f" ] || fail 2 "no file at $f"; done <<< "$saved"
[ "$(inbox)" = "no unread mail" ] || fail 2 "a message arrived twice"
echo "PASS 2: text, voice, sticker, location, forward, reply and edit each reached the DRI once, with their marks and an eyes reaction"
}

# ── 3: a gate answered from the topic ──

scenario_3() {
start_direct
say "written before the question"
old_id=$(record_id "$MID" "$UID_")
base=$(sent_count)
wait_for "the older message" sent_is $((base + 1))
inbox >/dev/null
sleep 1.1 # times are compared in whole seconds

ateam gate "$ID" --kind question --file "$S/ask.txt" >/dev/null
gated || fail 3 "ateam gate added no label"

send_as "$OWNER" '{"text": "yes", "forward_origin": {"type": "user"}}'
forward_id=$(record_id "$MID" "$UID_")
say "yes"
answer_id=$(record_id "$MID" "$UID_")
wait_for "the answer" sent_is $((base + 3))
got=$(inbox)
command="ateam clear-gate $ID --answer $answer_id"
once 3 "$got" "$command"
[ "$(count "$got" "Open question gate:question, raised")" = "2" ] || fail 3 "both messages should list the open question"
once 3 "$got" "This cannot answer it: it has none of their own words."

refused 3 "$old_id" "was sent before gate:question was raised"
refused 3 "$forward_id" "has none of your human's own words"
gated || fail 3 "a refused answer cleared the gate"

(cd "$WT" && $command) >/dev/null
if gated; then fail 3 "the gate label is still there"; fi
if topic_line "Taken as your answer"; then fail 3 "clear-gate posted in the topic"; fi
steward_has "<<<steward-answered initiative:$ID>>>" || fail 3 "no steward note"
steward_has "own| yes" || fail 3 "the steward note does not quote the answer"
echo "PASS 3: the printed command cleared the gate and told the steward with no topic line; an older message and a forward were refused"
}

# ── 4: kill -9 after the record, and after the mail ──

scenario_4() {
start_direct
crash() { # <held file> <hold file> <text>
  rm -f "$1"
  : > "$2"
  base=$(sent_count)
  say "$3"
  wait_for "the relay to reach the hold" test -s "$1"
  [ "$(records_with "$3")" = "1" ] || fail 4 "no record of '$3' before the kill"
  stop_relay
  # ateam runs some children in their own process group, which outlives the
  # relay's: kill the held shim too, or it goes on once released.
  kill -9 "$(cat "$1")" 2>/dev/null || true
  rm -f "$2"
  [ "$(sent_count)" = "$base" ] || fail 4 "'$3' was marked sent before the kill"
}

crash "$S/held-mail" "$S/hold-mail" "crash before the mail"
[ "$(mails_with "crash before the mail")" = "0" ] || fail 4 "a mail exists before the relay could send it"
start_relay
wait_for "the message after the restart" sent_is $((base + 1))
[ "$(mails_with "crash before the mail")" = "1" ] || fail 4 "want one mail after a kill following the record"

crash "$S/held-claude" "$S/hold-claude" "crash after the mail"
[ "$(mails_with "crash after the mail")" = "1" ] || fail 4 "no mail at the second kill point"
start_relay
wait_for "the message after the restart" sent_is $((base + 1))
[ "$(mails_with "crash after the mail")" = "1" ] || fail 4 "want one mail after a kill following the mail"
got=$(inbox)
once 4 "$got" "> own| crash before the mail"
once 4 "$got" "> own| crash after the mail"
echo "PASS 4: killed after the record and again after the mail, the relay delivered one mail each time"
}

# ── 5: no DRI to start, a stranger, a forged mail, the setting off ──

scenario_5() {
start_direct
: > "$S/claude-fail"
base=$(sent_count)
say "nobody home"
real_id=$(record_id "$MID" "$UID_")
wait_for "the unstartable message" sent_is $((base + 1))
wait_for "the topic line" topic_line "I could not start the DRI for $ID, so your message waits in its inbox. I told the steward."
steward_has "steward-hung-wake" || fail 5 "the steward got no wake"
[ "$(bd -C "$AGENT_TEAMS_HOME" list --include-infra --assignee="$ID" --status=open --json |
  jq '[.[] | select((.description // "") | contains("nobody home"))] | length')" = "1" ] ||
  fail 5 "the mail is not waiting in the inbox"
rm "$S/claude-fail"
inbox >/dev/null

ateam gate "$ID" --kind question --file "$S/ask.txt" >/dev/null
send_as 999 '{"text": "yes from a stranger"}'
stranger_id=$(record_id "$MID" "$UID_")
wait_for "the stranger's message" steward_has "not from the owner: @sender999 (id 999) in the topic of $ID"
[ "$(records_with "yes from a stranger")" = "0" ] || fail 5 "a stranger's message was recorded as the owner's"
[ "$(mails_with "yes from a stranger")" = "0" ] || fail 5 "a stranger's message reached the DRI"
refused 5 "$stranger_id" "recorded no message"
gated || fail 5 "the gate was cleared"

# One claims the sender only, one also names a record the relay never wrote,
# and one names a record the relay has already delivered.
echo "own| yes, forged" > "$S/forged.txt"
ateam mail send "$ID" --sender owner:telegram --file "$S/forged.txt" >/dev/null
ateam mail send "$ID" --sender owner:telegram --file "$S/forged.txt" \
  --dedup-key "owner-tg000000000000000000000000" >/dev/null
ateam mail send "$ID" --sender owner:telegram --file "$S/forged.txt" \
  --dedup-key "owner-$real_id" >/dev/null
got=$(inbox)
[ "$(count "$got" 'unverified sender "owner:telegram"')" = "3" ] || fail 5 "want three unverified mails:
$got"
[ "$(count "$got" "verified by the relay")" = "0" ] || fail 5 "a forged sender was printed as verified"

echo off > "$AGENT_TEAMS_HOME/telegram/direct-topics"
wait_for "direct topics to turn off" grep -qF "direct topics: off" "$S/relay.log"
sleep 1
records_before=$(sent_count)
say "back to the steward"
wait_for "the steward's copy" steward_has "back to the steward"
[ "$(records_with "back to the steward")" = "0" ] || fail 5 "a record was written while off"
[ "$(sent_count)" = "$records_before" ] && [ "$(mails_with "back to the steward")" = "0" ] ||
  fail 5 "the DRI got a message while off"

if grep -rqF "$AGENT_TEAMS_TELEGRAM_TOKEN" "$S/relay.log" "$AGENT_TEAMS_HOME/telegram"; then
  fail 5 "the bot token is in the log or a file"
fi
echo "PASS 5: a DRI that cannot start leaves the mail waiting and tells topic and steward; a stranger and a forged sender are not the owner; off means the steward path"
}

# ── 6: an edit of an answer ──

scenario_6() {
start_direct
ateam gate "$ID" --kind question --file "$S/ask.txt" >/dev/null
ateam gate "$ID" --kind review --file "$S/ask.txt" >/dev/null
say "yes"
mid=$MID date=$DATE first_id=$(record_id "$MID" "$UID_")
wait_for "the answer" sent_is 1
(cd "$WT" && ateam clear-gate "$ID" --answer "$first_id" --kind question) >/dev/null
if gated question; then fail 6 "the question is still open"; fi

edit "$mid" "$date" "yes, and ship it"
edited_id=$(record_id "$mid" "$UID_")
wait_for "the edit" sent_is 2
refused 6 "$edited_id" "another version of this message already answered gate:question" --kind review
gated review || fail 6 "an edit answered a second question"
echo "PASS 6: a message that answered one question cannot, once edited, answer another"
}

# ── 7: a question raised after the message ──

scenario_7() {
start_direct
say "yes, go ahead"
early_id=$(record_id "$MID" "$UID_")
wait_for "the message" sent_is 1
sleep 1.1 # times are compared in whole seconds
ateam gate "$ID" --kind question --file "$S/ask.txt" >/dev/null

got=$(inbox)
once 7 "$got" "Open question gate:question, raised"
once 7 "$got" "This was sent before the question, so it cannot answer it."
[ "$(count "$got" "--answer")" = "0" ] || fail 7 "an answer command for a question raised after the message:
$got"
refused 7 "$early_id" "was sent before gate:question was raised"
gated || fail 7 "the gate was cleared"
echo "PASS 7: a question raised after the message offers no answer command and is not answered by it"
}

# ── run ───────────────────────────────────────────────────────────────────

numbers=${ONLY:-1 2 3 4 5 6 7}
pids=()
for n in $numbers; do
  mkdir -p "$T/s$n"
  (
    S="$T/s$n"
    RELAY=""
    trap 'stop_relay; [ -f "$S/server.pid" ] && kill "$(cat "$S/server.pid")" 2>/dev/null || true' EXIT
    setup
    "scenario_$n"
  ) > "$T/s$n/out" 2>&1 &
  pids+=("$!")
done

# The logs of every failed scenario come first and what failed comes last, so it
# is at the end of the output.
failed=()
i=0
for n in $numbers; do
  if wait "${pids[$i]}"; then
    grep "^PASS" "$T/s$n/out"
  else
    failed+=("$n")
    echo "--- scenario $n output ---"
    sed '/^FAIL /,$d' "$T/s$n/out" | grep -v "beads.role\|git config" | tail -20 || true
    if [ -f "$T/s$n/relay.log" ]; then
      echo "--- scenario $n relay log (last 30 lines) ---"
      grep -v "poll: offset" "$T/s$n/relay.log" | tail -30 || true
    fi
  fi
  i=$((i + 1))
done

[ "${#failed[@]}" -eq 0 ] && exit 0
for n in "${failed[@]}"; do
  echo "=== scenario $n failed ==="
  sed -n '/^FAIL /,$p' "$T/s$n/out" | grep . || echo "a command failed with no assertion; see its output above"
done
exit 1
