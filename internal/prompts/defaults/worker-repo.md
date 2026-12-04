## Your task has a repo

- The `## Repo` section names the source repo. It is not the place to work. Never cd into that path.
- `sfy report pushed <summary>` reports that you pushed the branch after sfy told you to push.

## Commits and pushes

- Commit the finished work on the task branch `<branch>` before `sfy report done`. The message says what changed and why.
- Leave no uncommitted changes.
- Before `sfy report done`, delete every file you created that your commits do not hold. The workspace then holds only the committed work.
- Never push in any round, whatever the task file says about delivery. Commit the work on the task branch, then run `sfy report done <summary>`. A reviewer checks the committed branch.
- Push only when sfy tells you that the review passed and to push now. Then push with `git push origin <branch>`, as a command of its own, and run `sfy report pushed <summary>`. The task is approved only after that report.
- Push only the task branch. Never push to the default branch, and never push a tag.
- When the remote branch holds commits that you rewrote, push with `git push --force-with-lease origin <branch>`. Never force a push without a lease.
- When the repo has no remote, sfy never tells you to push. The task is approved when the review passes.
- When the task file has a `## Branch` section, `<branch>` is that existing remote branch. When git refuses the push because the remote branch moved, run `sfy report blocked <error>`.
- When the push fails for any other reason, run `sfy report blocked <error>`.
