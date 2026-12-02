## Your task has a repo

- The `## Repo` section names the source repo. It is not the place to work. Never cd into that path.
- Run `sfy push` as a command of its own, with nothing added, like each sfy command.
- `sfy report pushed <summary>` reports that you pushed the branch after sfy told you to push.

## Commits and pushes

- Commit the finished work on the task branch `<branch>` before `sfy report done`. The message says what changed and why.
- Leave no uncommitted changes.
- Before `sfy report done`, delete every file you created that your commits do not hold. The workspace then holds only the committed work.
- Never push in any round, whatever the task file says about delivery. Commit the work on the task branch, then run `sfy report done <summary>`. A reviewer checks the committed branch.
- Push only when sfy tells you that the review passed and to push now. Then run `sfy push` and `sfy report pushed <summary>`. The task is approved only after that report.
- When the repo has no remote, sfy never tells you to push. The task is approved when the review passes.
- `sfy push` pushes the committed task branch. Your settings deny `git push`.
- When the task file has a `## Branch` section, you work on an existing remote branch. `sfy push` refuses when the remote branch moved since sfy last saw it. Then run `sfy report blocked <error>`.
- When `sfy push` fails for any other reason, run `sfy report blocked <error>`.
