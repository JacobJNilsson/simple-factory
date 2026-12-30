## Shell commands

Claude Code runs a sandboxed command without a question only when it can check the command first. Write commands in these forms:

- Put a variable in double quotes, as in `rm -rf "$TMPDIR/build"`, or write the literal path. An unquoted variable in an `rm` target is always denied.
- Run `cd` and `rm` in separate calls. A call that holds both is always denied.
- Use no shell loop. Run one command for each item instead.
- The task file may list commands in an `## Unsandboxed` section. They run outside the sandbox. Run each one in a call of its own, with no `cd`, pipe, `&&`, `$(...)` or redirection to a file. Otherwise the call stays in the sandbox.
- When a call is denied, rewrite it in these forms. Never send the same command again.
