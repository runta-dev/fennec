# Projects and threads

A user groups work into projects and asks for work in threads. A thread runs as a session on the cloud computer. Projects on this device's local board can be created and listed while signed out. Threads, cloud projects and `fen session` need sign-in.

## Sub-features

- `pt-local-list` lists the local board's projects.
- `pt-local-create` creates a project on the local board.
- `pt-local-threads` lists a local project's threads.
- `pt-local-disk` stores the project under `~/.fen/boards/local`.
- `pt-thread-create` creates a thread, which needs sign-in.
- `pt-session` runs `fen session create|steer|status|output|answer|stop|retry|download`, which needs sign-in.
- `pt-cloud-list` lists cloud projects, which needs sign-in.

## How to get to it (user POV)

- Run `fen projects [--local]` and `fen threads <project> [--local]`.
- Run `fen session <command> --project <id> [--number <n>] --json`. `fen session --help` lists the flags.
- Create a project in the Desktop window. It sends `board.local.call` to the daemon. `fen control board.local.call` sends the same call.
- Use the menu bar or the iPhone app. These entry points need macOS or iOS.

## Driving it with fenbox

Preconditions:

- Run `board` is fresh and `$S doctor board` is all PASS.

- **PT1 Empty board.** Run `$S fen board --step PT1 -- projects --local`. Exit 0, and stdout is `[]`.
- **PT2 Create a project.** Run `printf '%s' '{"method":"POST","path":"/v1/projects","body":{"name":"Fox den"}}' | $S fen board --step PT2 -- control board.local.call`. Exit 0, and stdout has `"id":"fox-den-<6 hex>"`, `"key":"FOX"` and `"name":"Fox den"`. Use that ID as `<id>` below.
- **PT3 List it.** Run `$S fen board --step PT3 -- projects --local`. Exit 0, and stdout has one project with `"name":"Fox den"`, `"sync_status":"offline"` and `"open":0`.
- **PT4 No threads yet.** Run `$S fen board --step PT4 -- threads <id> --local`. Exit 0, and stdout is `[]`.
- **PT5 Unknown project.** Run `$S fen board --step PT5 -- threads nosuch --local`. Exit 1, and stderr is `Not found`.
- **PT6 Stored on disk.** Run `$S snapshot board pt-created`. The evidence has `state/pt-created/.fen/boards/local/projects/<id>/project.json`, and `replica.json` next to `projects/` contains `Fox den`.
- **PT7 Thread needs sign-in.** Run `printf '%s' '{"method":"POST","path":"/v1/projects/<id>/requests","body":{"author":"me","title":"Write a haiku","body":"About foxes."}}' | $S fen board --step PT7 -- control board.local.call`. Exit 1, and stderr is `Sign in to Fennec`.
- **PT8 Session needs sign-in.** Run `$S fen board --step PT8 -- session create --project <id> --title "Write a haiku" --body "About foxes." --json`. Exit 3, and stderr is `{"error":{"code":"login_required","exit_code":3,"message":"Run fen login to sign in"}}`.
- **PT9 Cloud list needs sign-in.** Run `$S fen board --step PT9 -- projects`. Exit 1, and stderr is `Sign in to Fennec`.
- **PT10 Signed-in thread.** With `$S doctor board` showing `signed_in`, repeat PT8. Exit 0, and stdout has a `number`. Then `$S fen board --step PT10 -- session status --project <id> --number <n> --json` shows the thread. Without a test account, report PT10 SKIPPED.

## Gotchas

- `fen projects` and `fen threads` without `--local` read the cloud board and exit 1 while signed out.
- Exit codes differ by command. `fen session` exits 3 for sign-in required, and `fen projects` and `fen control` exit 1.
- Thread creation on the local board goes to the cloud computer, so it fails while signed out even with `--local` reads working.
