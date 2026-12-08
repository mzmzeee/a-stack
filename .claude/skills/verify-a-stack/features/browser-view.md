# Browser view

The Operator opens a read-only browser view of a Session through a one-time link. The Now tab shows the Session's Tasks by status and updates live; the only write is answering a Needs you question.

## Sub-features

- `view-link` makes a one-time view URL for a Session.
- `view-now` shows the Session name, Agent and Task counts, and the Tasks on the Now tab.
- `view-tabs` switches between Now, Graph and Agents.

## How to get to it (user POV)

- Run `a-stack` in the project folder, or `a-stack open --workspace WS --session SESSION`.
- With `--no-browser`, the command prints the URL instead of starting a browser.

## Driving it with agent-browser

Preconditions:

- Baseline state from [README.md](./README.md), `run.env` sourced.
- At least one Task exists, for example from [mail.md](./mail.md), titled `Verify: mail`.
- `agent-browser` is on `PATH`. Set `browser_session="verify-a-stack-${VERIFY_RUN##*.}"` to give this run its own browser session.

- **Make the link.** Run `URL=$($C run view-open -- open --workspace $WS --session $SESSION --no-browser | jq -r .data.url)`. `URL` starts with the `http://127.0.0.1:` address that `doctor` prints.
- **Open it.** Run `agent-browser --session "$browser_session" open "$URL"` and `agent-browser --session "$browser_session" wait --text "Verify: mail"`. The wait returns when the text appears.
- **Read the Now tab.** Run `agent-browser --session "$browser_session" snapshot > "$EVIDENCE/view-now.aria.txt"`. It holds `tab "Now" [selected]`, `heading "Verify"` and `2 agents`.
- **Proof.** Run `agent-browser --session "$browser_session" screenshot "$EVIDENCE/view-now.png"`.
- **Close.** Run `agent-browser --session "$browser_session" close`.

## Gotchas

- The link works once and only for about a minute. Make a new one for each `open`.
- `control.sh run` records the URL in `$EVIDENCE/steps`. It dies with `down`, but do not paste it anywhere shared.
- `a-stack open` without `--no-browser` starts the user's default browser. Always pass `--no-browser`.
- The view shows at most what the Operator sees; it cannot send mail, so drive mail with [mail.md](./mail.md).
