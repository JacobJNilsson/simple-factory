# Transcript fixtures

Each file holds lines of a transcript of Claude Code 2.1.358.
The texts in them are scratch texts, and the number at the end of a mark names the case.

## How they were made

The lead agent ran `claude --settings settings.json` in an empty folder from `mktemp -d`, outside every factory.
The settings file held these hooks:

```json
{"hooks": {
  "SessionStart": [{"hooks": [{"type": "command", "command": "printf '{\"hookSpecificOutput\":{\"hookEventName\":\"SessionStart\",\"watchPaths\":[\"%s/note\"]}}' \"$PWD\""}]}],
  "FileChanged": [{"hooks": [{"type": "command", "command": "cat note >&2; : > note; exit 2", "asyncRewake": true, "timeout": 10}]}],
  "Stop": [{"hooks": [{"type": "command", "command": "if [ -s stopnote ]; then cat stopnote >&2; : > stopnote; exit 2; fi"}]}]
}}
```

A write to `note` gives hook output through `FileChanged`.
A write to `stopnote` gives it through the `Stop` hook.
After each step, the new lines of the transcript went into one file.

| File | Step | Marks |
| --- | --- | --- |
| `typed-idle.jsonl` | type a text into an idle session | 001 |
| `rewake-idle.jsonl` | write `note` while the session waits | 004 |
| `typed-rewake-stop-busy.jsonl` | during a turn without tools, type a text and write `note` and `stopnote` | 002, 003, 005 |
| `typed-rewake-mid-turn.jsonl` | during a turn with tool calls, type a text and write `note` | 012, 013 |
| `tool-result.jsonl` | ask for a `printf` of a mark | 006 |
| `tool-long-output.jsonl` | ask for `seq 1 300000` and then a `printf` of a mark | 007 |
| `escape-queued.jsonl` | type a text during a turn and press Escape | 008 |
| `subagent-main.jsonl`, `subagent-side.jsonl` | ask a subagent to run a `printf` of a mark | 009 |
| `resume-compact.jsonl` | resume the session, type a text and run `/compact` | 010 |

`subagent-side.jsonl` comes from the subagent's own file, `subagents/agent-*.jsonl`.

## What was cut

Each record keeps only some of its fields.
`[cut]` marks the middle of a long text.
`toolUseResult` holds `full output` in place of the tool's output, and `example` replaces private path parts.
