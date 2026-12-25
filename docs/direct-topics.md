# Direct topics on a laptop

With direct topics on, what you write in an initiative's Telegram topic goes straight to its DRI. The Steward does not relay it. A Dispatcher cloud run already works this way; this page is about `ateam relay` on your own machine.

## What goes direct

A message goes direct when all of these hold:

- you sent it (your Telegram user id matches the configured owner id),
- it is in the topic of one open work initiative claimed on this machine,
- direct topics are on.

Text, photos, files, voice notes, stickers, locations, replies, forwards and edits all go. An edit arrives as the whole new version. An edit that changes nothing and a live location update are dropped.

Everything else takes its earlier path: the General topic, DMs, the Briefings topic, review initiatives, PO initiatives, closed initiatives, and topics the relay cannot place. Someone else writing in a work topic reaches the Steward as an unrouted message that says it is not from you, and answers no question. Without a configured owner id, or with direct topics off, nothing changes from before.

## Setup

1. Update the plugin and restart the relay by hand.
2. Until an owner id is set, the relay log prints the line to run:

   ```bash
   echo <your Telegram user id> > ~/.agent-teams/telegram/owner-id
   ```

   It takes effect within one poll (about 30 seconds), with no second restart.

## On and off

```bash
echo off > ~/.agent-teams/telegram/direct-topics   # off
rm ~/.agent-teams/telegram/direct-topics           # on again
```

The environment variables `AGENT_TEAMS_TELEGRAM_OWNER_ID` and `AGENT_TEAMS_TELEGRAM_DIRECT_TOPICS` win over the files. A value other than `on` or `off` counts as off. A bad owner id counts as not set. `clear-gate --answer` checks the owner id too, so if you set it only by environment, set it for the relay and for the DRI sessions.

The paths on this page assume the default workspace; use `$AGENT_TEAMS_HOME` if you set it.

## What you see

The relay reacts with 👀 once it has put your message in the DRI's mailbox. A stopped DRI is started. If it cannot be started (a failed resume, a disabled repo, a session list that cannot be read, or on a hosted workspace a session that is listed but not running), the message waits in its mailbox, the topic says so, and the Steward is told. If the message cannot be mailed after at least five tries over ten minutes or more, it goes to the Steward instead and the topic says so; with no Steward the relay keeps trying. If the initiative closes before the message is mailed, it goes to the Steward instead. `ateam close` refuses while one of your messages is unread.

## Answering a question

Answer in the topic, or reply to the question. The DRI reads your message with the list of open questions and decides which one you answered, then runs:

```bash
ateam clear-gate <initiative-id> --answer <message-id> [--pr <url>] [--kind question|review|live-test-review]
```

The command checks that the message is yours, is for this initiative, has words of your own (a forward cannot answer), and was sent after the question was raised. It then clears that one question, posts "Taken as your answer" in the topic, and tells the Steward so it can record the verdict. If the DRI cannot tell what you meant, it asks you in the topic and leaves the question open.

A question raised before the upgrade cannot be answered this way; the DRI raises it again.

The DRI answers you in the topic, in 600 characters at most.

## Where records are kept

| Path under `~/.agent-teams` | What it holds |
|---|---|
| `telegram/owner/<message-id>.json` | your message, written by the relay after it checked the chat and your sender id (directory 0700, file 0600) |
| `telegram/owner/<message-id>.sent.json` | that it was mailed to the DRI |
| `telegram/owner/<message-id>.answer.json` | the question it answered |
| `gates/<initiative-id>.json` | when each open question was raised, and what it asked |
| `telegram/inbox/` | files you sent, for 7 days |

Sent records are removed after 30 days, when the relay starts.

`ateam mail inbox` marks a mail `from: owner:telegram (verified by the relay on this machine)` only when such a record exists for that initiative. Anything else claiming to be you is printed as an unverified sender.

## Limits

- **A process running as you on the laptop can fake this mail** by writing the record file itself. That is also true without this feature.
- "Sent after the question was raised" compares Telegram's clock with the laptop's. A slow laptop clock lets a message sent just before the question pass.
- Telegram keeps updates for 24 hours. A relay that is down longer loses them.
- If beads cannot be read when a message arrives, it takes the unrouted path, and a machine that is not the fallback responder drops it. Kinds other than text, photo and file are dropped then.
- A DRI waiting on a dialog in its own terminal reads your message only after the dialog is answered.
- While the mail store is down the relay retries. The only sign in the topic is the missing 👀, and with no Steward one line after ten minutes.
