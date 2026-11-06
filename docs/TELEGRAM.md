# Telegram channel

Telegram Bot API long polling uses outbound HTTPS only; no webhook or inbound port. Bot chats are **not end-to-end encrypted**. Keep private material and secrets out of Telegram prompts and replies. The outbound filter blocks common sensitive paths and labels, but cannot guarantee detection of every secret.

Create `~/.config/agent-bridge/telegram.env` as a regular file owned by the current user with mode `0600`:

```dotenv
TELEGRAM_BOT_TOKEN=your-token
# TELEGRAM_CHAT_ID is written by pairing
TELEGRAM_OLLAMA_MODEL=gpt-oss:20b
TELEGRAM_NUDGE_WAIT=30m
TELEGRAM_NUDGE_QUIET=30m
TELEGRAM_NUDGE_REPEAT=2h
```

Run `agent-bridge telegram pair` locally. Start `agent-bridge telegram serve` or install the packaged user service. Send the printed code once to the bot within ten minutes. The service records that chat ID and silently ignores all others. `telegram send TEXT`, `telegram status`, and `telegram nudge` are local CLI commands. Install `packaging/telegram-nudge.yaml` with `agent-bridge schedule add FILE`, then approve it through the existing approval registry. The file is an example, not installed by this repository.

The default agent is Ollama. `/agent claude`, `/agent codex`, `/agent ollama [model]` switch EPM conversations; `/agents` reports the selection and live monitor rows; `/new` starts fresh. Telegram queues messages while a turn is running. Claude and Codex resume their own session IDs; Ollama history is held in the private Telegram state file. Telegram agent turns are read only. Tool permission requests cannot be approved through an agent message. Coding tasks still require a supervised coding worker. Approval buttons are for bridge registry requests; publishing, payment, credentials and `claude-deep` remain desktop only.

The nudge reads pending schedule and launcher approval files for age. It scans recent `~/.claude/projects/**/*.jsonl` and `~/.codex/sessions/**/*.jsonl` user-event timestamps, the same session data used by the monitor, plus the Telegram state's last accepted update. Missing or unreadable monitor data fails closed. It sends after the oldest item exceeds `TELEGRAM_NUDGE_WAIT`, no user prompt has arrived within `TELEGRAM_NUDGE_QUIET`, and that item has not been nudged within `TELEGRAM_NUDGE_REPEAT`.
