---
name: terminal-demo
description: >-
  Records short, shareable terminal demos of alang (GIF and MP4) with vhs, in
  the project's house style: Catppuccin Mocha, 1280x720, a real model, a
  program shown with cat and then run, and scripted answers to permission
  prompts. Use when asked to record, re-record or make a demo, screencast,
  GIF or video of alang in a terminal, for social media, the README or docs.
---

# Recording alang terminal demos

Demos are recorded with [vhs](https://github.com/charmbracelet/vhs) from a
`.tape` script against a real model, so they show real behavior. A demo is
about 15 to 30 seconds and tells one story: show a short program, run it,
and let the viewer see the interesting moment (a permission prompt, a tool
call, a delegation) in the trace.

## Style

Keep every demo consistent. Start from [demo.tape](demo.tape) and only
change the story section.

| Setting | Value |
|---|---|
| Theme | `Catppuccin Mocha` |
| Size | 1280x720 (16:9), `FontSize 22`, `Padding 32` |
| Window | `WindowBar Colorful` |
| Typing | `TypingSpeed 45ms`, 400ms pause before each Enter |
| Prompt | `$ ` (set with `PS1` while hidden) |
| Outputs | both `demo.gif` and `demo.mp4` |

Structure:

1. Hidden setup: `cd` into the project, set `PS1`, `clear`.
2. `cat main.al`, then a 3s pause so viewers can read the program.
3. `alang .` to run it.
4. Answer each prompt after it appears, with a 2s to 2.5s pause first, so
   viewers can read what is being asked.
5. Wait for the shell prompt to come back, then hold the final frame for 4s.

## The demo program

* At most about 8 lines, and no line longer than 85 characters, so nothing
  wraps at 1280 px.
* End with `print(...)`. Script mode doesn't show the program's last value.
* Make model replies short and readable: say "Reply briefly, in plain text."
  in the instructions, or the answer shows raw Markdown.
* For permission demos, say "one command per call" so each step gets its
  own prompt, and ask for something harmless followed by something to
  deny, such as listing files and then deleting one.
* Use a throwaway project folder with a few small files, never the repo.
  Put it in the conversation's scratch directory, for example
  `scratch/demo/project/` with the tape in `scratch/demo/`.

## Steps

1. **Install the current alang** so the demo shows the latest prompts and
   trace: `make install` in the repo.
2. **Write the project and program** as described above.
3. **Dry run** without vhs to see what the model does and what to wait for.
   `script` gives alang a terminal, and the sleeps feed answers to the
   prompts:

   ```sh
   (sleep 8; printf 'y\n'; sleep 10; printf 'n\n'; sleep 15) \
     | script -q /dev/null alang . 2>&1 | sed 's/\x1b\[[0-9;]*m//g'
   ```

   Check that each prompt appears as expected and the reply is short. Adjust
   the instructions until it does. Restore any files the run changed.
4. **Write the tape** from [demo.tape](demo.tape). Every `Wait` needs a
   pattern that appears only once the step you are waiting for has
   happened (see Gotchas).
5. **Record**: `vhs demo.tape` in the tape's folder. It needs network access
   (the model API) and local ports (vhs runs ttyd and a headless browser),
   so run it outside the sandbox.
6. **Check frames** before handing it over. Look at the program frame, the
   prompt and the final frame:

   ```sh
   ffmpeg -v error -y -ss 4 -i demo.mp4 -frames:v 1 program.png
   ffmpeg -v error -y -sseof -1 -i demo.mp4 -frames:v 1 final.png
   ```

   View them and check that nothing wraps, nothing is cut off, and the story
   reads clearly.
7. **Deliver** the GIF, the MP4 and the tape as artifacts, with a short
   description of what the demo shows. Mention that re-recording gives
   different wording, because the model is real.

## Gotchas

* **Waiting for the second prompt.** After the first answer, `Allow?` is
  still on screen, so `Wait+Screen /Allow\?/` returns at once. Wait for
  something specific to the next request instead, such as `/"rm /`.
* **Waiting for the end.** vhs trims trailing spaces, so the prompt line is
  `$`, not `$ `. Use `Wait+Line@120s /^\$\s*$/`.
* **Timeouts.** Give every `Wait` an explicit timeout such as `@120s`. Model
  calls take seconds, and a failed wait aborts the recording without
  output.
* **Unpredictable models.** If the model merges steps or skips a prompt,
  the tape waits forever. Tighten the instructions and dry run again rather
  than adding more waits.
* **Escaped JSON.** Prompts should show inputs as typed (`&&`, `<`). If they
  show `\u0026`, the approver's JSON encoding needs `SetEscapeHTML(false)`.
* **Leftover changes.** A run can modify the project (for example, if a
  delete is allowed). Reset the files before each take.
