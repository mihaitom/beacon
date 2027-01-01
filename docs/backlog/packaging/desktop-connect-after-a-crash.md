# Desktop: connect outlives a crashed app, and nobody restarts a crashed connect

**Status:** open, found in a review on 2027-01-01 by reading the code. Left out
of the release because it has to be tried on macOS, Windows and Linux.

Both in `src/main/index.ts`:

- **The app dies without quitting** (Task Manager, force quit, a crash).
  connect is only ended in `finishQuit()` and does not notice by itself. The
  cast plays on, and the next start finds the port taken: with a fixed port the
  app takes another one, a Home Assistant set up by hand no longer finds it, and
  two backends write to one data directory.
- **connect dies.** The handler for its exit only writes a log line. The app
  stays open and can neither play nor browse until somebody starts it again.

## What could be done

- Give connect a pipe as stdin and let it shut down at its end. That works on
  all three systems, and needs a switch so that Docker and `pnpm dev` are not
  affected.
- Start connect again on the same port and with the same token, after a short
  wait and only a few times in a row, and not while quitting. The app has to
  send it `/config` again, as after a restart of the server.
