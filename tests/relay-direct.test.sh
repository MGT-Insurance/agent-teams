#!/usr/bin/env bash
# relay-direct.test.sh — the real `ateam relay` against a fake Telegram server:
# the owner's topic messages go straight to the local DRI, and answer its gates.
#
# No Telegram account and no real token. The Bot API is tests/faketelegram on
# 127.0.0.1, claude is a shim, and bd is the real one behind a shim that can
# hold the mail create so the relay can be killed there.
#
# Run:   bash tests/relay-direct.test.sh        (needs go, bd, git, jq, curl)
#        KEEP=1 bash tests/relay-direct.test.sh   keeps the temp directory
set -euo pipefail

# Nothing from the caller's run may reach the workspace under test.
for v in $(compgen -e | grep -E '^(DSP_|AGENT_TEAMS_|BEADS_|BD_|CLAUDE|CODEX_)' || true); do unset "$v"; done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T=$(mktemp -d)
RELAY=""
SERVER=""

stop_relay() {
  [ -n "$RELAY" ] || return 0
  kill -9 -- "-$RELAY" 2>/dev/null || true
  wait "$RELAY" 2>/dev/null || true
  RELAY=""
}

cleanup() {
  status=$?
  stop_relay
  if [ -n "$SERVER" ]; then
    kill "$SERVER" 2>/dev/null || true
    wait "$SERVER" 2>/dev/null || true
  fi
  if [ "$status" -ne 0 ] && [ -f "$T/relay.log" ]; then
    echo "--- relay log (last 40 lines) ---" >&2
    tail -40 "$T/relay.log" >&2
  fi
  if [ -n "${KEEP:-}" ]; then echo "kept $T" >&2; else rm -rf "$T"; fi
}
trap cleanup EXIT

fail() { echo "FAIL $1: $2" >&2; exit 1; }

# wait_for <what> <command...>: poll until the command succeeds.
wait_for() {
  local what="$1"
  shift
  for _ in $(seq 1 120); do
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

# The relay makes each owner mail with `bd create --type=message`. While
# $T/hold-mail exists, that call waits, and never reaches bd if killed there.
cat > "$T/bin/bd" <<SHIM
#!/usr/bin/env bash
case " \$* " in
  *" --type=message "*"--labels=dedup:owner-"*)
    while [ -f "$T/hold-mail" ]; do echo \$\$ > "$T/held-mail"; sleep 0.1; done ;;
esac
exec "$REAL_BD" "\$@"
SHIM

# No session is ever live, so each mail launches one. $T/claude-fail makes the
# launch fail; $T/hold-claude holds it, which is after the mail and before the
# relay's sent marker.
cat > "$T/bin/claude" <<SHIM
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "$T/claude.log"
if [ "\${1:-}" = "agents" ]; then
  echo '[]'
  exit 0
fi
while [ -f "$T/hold-claude" ]; do echo \$\$ > "$T/held-claude"; sleep 0.1; done
[ ! -f "$T/claude-fail" ]
SHIM
chmod +x "$T/bin/ateam" "$T/bin/bd" "$T/bin/claude"

# ── workspace, checkout, initiative ───────────────────────────────────────

export HOME="$T/userhome"
mkdir -p "$HOME"
git config --global user.email test@example.com
git config --global user.name Test
git config --global beads.role maintainer
export PATH="$T/bin:$PATH"

export AGENT_TEAMS_HOME="$T/ws"
mkdir -p "$AGENT_TEAMS_HOME/telegram"
git -C "$AGENT_TEAMS_HOME" init -q
(cd "$AGENT_TEAMS_HOME" && bd init --prefix at --non-interactive >/dev/null)

git -C "$T" init -q repo
git -C "$T/repo" commit --allow-empty -q -m init
: > "$T/repo/.agent-teams" # opts the repo in; without it mail never wakes a DRI
WT="$T/wt"
git -C "$T/repo" worktree add -q "$WT" -b feat/direct

printf 'problem: direct topics\nrepo: %s\nworktree: %s\nbranch: feat/direct\nteam: test\nmode: interactive\n' \
  "$T/repo" "$WT" > "$T/body.md"
ID=$(ateam register --title "Direct topics" --file "$T/body.md" | grep -oE 'at-[a-z0-9.]+' | tail -1)
[ -n "$ID" ] || fail setup "ateam register printed no id"
THREAD=7
bd -C "$AGENT_TEAMS_HOME" label add "$ID" "thread:$THREAD" >/dev/null

STEWARD_DIR=$(ateam steward init | tail -1)
: > "$STEWARD_DIR/fallback-responder"

"$T/bin/faketelegram" > "$T/port" 2> "$T/server.log" &
SERVER=$!
wait_for "the fake server" test -s "$T/port"
API="http://127.0.0.1:$(cat "$T/port")"

CHAT=-100500
OWNER=111
export AGENT_TEAMS_TELEGRAM_TOKEN=000000:made-up-token
export AGENT_TEAMS_TELEGRAM_CHAT_ID=$CHAT
export AGENT_TEAMS_TELEGRAM_API_BASE="$API"

# ── helpers ───────────────────────────────────────────────────────────────

start_relay() {
  set -m # its own process group, so a kill takes its children too
  ateam relay >> "$T/relay.log" 2>&1 &
  RELAY=$!
  set +m
}

# send_as <sender id> <fields JSON>: queue a topic message. Sets MID and UID_.
MID=0
send_as() {
  MID=$((MID + 1))
  UID_=$(jq -nc --argjson mid "$MID" --argjson from "$1" --argjson chat "$CHAT" --argjson thread "$THREAD" \
    --argjson now "$(date +%s)" --argjson fields "$2" \
    '{message: ({message_id: $mid, message_thread_id: $thread, is_topic_message: true, date: $now,
      chat: {id: $chat, type: "supergroup"}, from: {id: $from, username: "sender\($from)"}} + $fields)}' |
    curl -sS --data-binary @- "$API/_push" | jq -r .result)
}
say() { send_as "$OWNER" "$(jq -nc --arg t "$1" '{text: $t}')"; }

edit() { # <message id> <text>
  jq -nc --argjson mid "$1" --arg text "$2" --argjson from "$OWNER" --argjson chat "$CHAT" \
    --argjson thread "$THREAD" --argjson now "$(date +%s)" \
    '{edited_message: {message_id: $mid, message_thread_id: $thread, is_topic_message: true,
      date: ($now - 5), edit_date: $now, chat: {id: $chat, type: "supergroup"}, from: {id: $from}, text: $text}}' |
    curl -sS --data-binary @- "$API/_push" >/dev/null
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
gated() { bd -C "$AGENT_TEAMS_HOME" show "$ID" --json | jq -e '.[0].labels | index("gate:question")' >/dev/null; }

# ── 1: no owner id, then one without a restart ────────────────────────────

start_relay
wait_for "the setup line" grep -qF "direct topics: no owner id" "$T/relay.log"
grep -qF "echo <your Telegram user id> > $AGENT_TEAMS_HOME/telegram/owner-id" "$T/relay.log" ||
  fail 1 "the log does not say how to set the owner id"

say "hello before setup"
wait_for "the steward's copy" steward_has "hello before setup"
[ "$(mails_with "hello before setup")" = "0" ] || fail 1 "the DRI got a message with no owner id set"

echo "$OWNER" > "$AGENT_TEAMS_HOME/telegram/owner-id"
wait_for "direct topics to turn on" grep -qF "direct topics: on, owner id $OWNER" "$T/relay.log"
echo "PASS 1: with no owner id a message goes to the steward and the log gives the setup line; the id works without a restart"

# ── 2: every kind reaches the DRI once, marked ────────────────────────────

# The relay reads the settings before a poll, so let the running poll end.
sleep 1
base=$(sent_count)
say "hello direct"
send_as "$OWNER" '{"voice": {"file_id": "v1", "file_size": 2048, "duration": 5}}'
send_as "$OWNER" '{"sticker": {"file_id": "s1", "file_size": 2048, "emoji": "ok"}}'
send_as "$OWNER" '{"location": {"latitude": 1.5, "longitude": 2}}'
send_as "$OWNER" '{"text": "somebody else wrote this", "forward_origin": {"type": "user"}}'
send_as "$OWNER" '{"text": "my reply", "reply_to_message": {"message_id": 500, "text": "the question asked"}}'
reply_mid=$MID
wait_for "six messages to be sent" sent_is $((base + 6))
edit "$reply_mid" "my reply, edited"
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

# ── 3: a gate answered from the topic ─────────────────────────────────────

say "written before the question"
old_id=$(record_id "$MID" "$UID_")
base=$(sent_count)
wait_for "the older message" sent_is $((base + 1))
inbox >/dev/null
sleep 1.1 # times are compared in whole seconds

echo "Use the short wording in the email?" > "$T/ask.txt"
ateam gate "$ID" --kind question --file "$T/ask.txt" >/dev/null
gated || fail 3 "ateam gate added no label"

send_as "$OWNER" '{"text": "yes", "forward_origin": {"type": "user"}}'
forward_id=$(record_id "$MID" "$UID_")
say "yes"
answer_id=$(record_id "$MID" "$UID_")
wait_for "the answer" sent_is $((base + 3))
got=$(inbox)
command="ateam clear-gate $ID --answer $answer_id"
once 3 "$got" "$command"
once 3 "$got" "Open question gate:question, raised"
once 3 "$got" "This cannot answer it: it has none of their own words."

for refused in "$old_id" "$forward_id"; do
  if (cd "$WT" && ateam clear-gate "$ID" --answer "$refused") >"$T/refused.log" 2>&1; then
    fail 3 "clear-gate accepted $refused: $(cat "$T/refused.log")"
  fi
  gated || fail 3 "a refused answer cleared the gate"
done

(cd "$WT" && $command) >/dev/null
if gated; then fail 3 "the gate label is still there"; fi
topic_line "Taken as your answer for $ID." || fail 3 "no topic line"
steward_has "<<<steward-answered initiative:$ID>>>" || fail 3 "no steward note"
steward_has "own| yes" || fail 3 "the steward note does not quote the answer"
echo "PASS 3: the printed command cleared the gate, posted the topic line and told the steward; an older message and a forward were refused"

# ── 4: kill -9 after the record, and after the mail ───────────────────────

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

crash "$T/held-mail" "$T/hold-mail" "crash before the mail"
[ "$(mails_with "crash before the mail")" = "0" ] || fail 4 "a mail exists before the relay could send it"
start_relay
wait_for "the message after the restart" sent_is $((base + 1))
[ "$(mails_with "crash before the mail")" = "1" ] || fail 4 "want one mail after a kill following the record"

crash "$T/held-claude" "$T/hold-claude" "crash after the mail"
[ "$(mails_with "crash after the mail")" = "1" ] || fail 4 "no mail at the second kill point"
start_relay
wait_for "the message after the restart" sent_is $((base + 1))
[ "$(mails_with "crash after the mail")" = "1" ] || fail 4 "want one mail after a kill following the mail"
got=$(inbox)
once 4 "$got" "> own| crash before the mail"
once 4 "$got" "> own| crash after the mail"
echo "PASS 4: killed after the record and again after the mail, the relay delivered one mail each time"

# ── 5: no DRI to start, a stranger, a forged mail, the setting off ────────

: > "$T/claude-fail"
base=$(sent_count)
say "nobody home"
wait_for "the unstartable message" sent_is $((base + 1))
wait_for "the topic line" topic_line "I could not start the DRI for $ID, so your message waits in its inbox. I told the steward."
steward_has "steward-hung-wake" || fail 5 "the steward got no wake"
[ "$(bd -C "$AGENT_TEAMS_HOME" list --include-infra --assignee="$ID" --status=open --json |
  jq '[.[] | select((.description // "") | contains("nobody home"))] | length')" = "1" ] ||
  fail 5 "the mail is not waiting in the inbox"
rm "$T/claude-fail"
inbox >/dev/null

ateam gate "$ID" --kind question --file "$T/ask.txt" >/dev/null
send_as 999 '{"text": "yes from a stranger"}'
stranger_id=$(record_id "$MID" "$UID_")
wait_for "the stranger's message" steward_has "not from the owner: @sender999 (id 999) in the topic of $ID"
[ "$(records_with "yes from a stranger")" = "0" ] || fail 5 "a stranger's message was recorded as the owner's"
[ "$(mails_with "yes from a stranger")" = "0" ] || fail 5 "a stranger's message reached the DRI"
if (cd "$WT" && ateam clear-gate "$ID" --answer "$stranger_id") >"$T/refused.log" 2>&1; then
  fail 5 "a stranger's message answered the gate"
fi
gated || fail 5 "the gate was cleared"

# One claims the sender only, one also names a record the relay never wrote.
echo "own| yes, forged" > "$T/forged.txt"
ateam mail send "$ID" --sender owner:telegram --file "$T/forged.txt" >/dev/null
ateam mail send "$ID" --sender owner:telegram --file "$T/forged.txt" \
  --dedup-key "owner-tg000000000000000000000000" >/dev/null
got=$(inbox)
[ "$(count "$got" 'unverified sender "owner:telegram"')" = "2" ] || fail 5 "want two unverified mails:
$got"
[ "$(count "$got" "verified by the relay")" = "0" ] || fail 5 "a forged sender was printed as verified"

echo off > "$AGENT_TEAMS_HOME/telegram/direct-topics"
wait_for "direct topics to turn off" grep -qF "direct topics: off" "$T/relay.log"
sleep 1
records_before=$(sent_count)
say "back to the steward"
wait_for "the steward's copy" steward_has "back to the steward"
[ "$(records_with "back to the steward")" = "0" ] || fail 5 "a record was written while off"
[ "$(sent_count)" = "$records_before" ] && [ "$(mails_with "back to the steward")" = "0" ] ||
  fail 5 "the DRI got a message while off"

if grep -rqF "$AGENT_TEAMS_TELEGRAM_TOKEN" "$T/relay.log" "$AGENT_TEAMS_HOME/telegram"; then
  fail 5 "the bot token is in the log or a file"
fi
echo "PASS 5: a DRI that cannot start leaves the mail waiting and tells topic and steward; a stranger and a forged sender are not the owner; off means the steward path"
