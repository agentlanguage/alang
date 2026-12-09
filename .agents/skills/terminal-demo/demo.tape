# alang terminal demo, house style. Copy next to a project/ folder that
# holds main.al, then run: vhs demo.tape
# Only the story section changes between demos.

Output demo.gif
Output demo.mp4

Set Shell "bash"
Set FontSize 22
Set Width 1280
Set Height 720
Set Padding 32
Set Theme "Catppuccin Mocha"
Set TypingSpeed 45ms
Set WindowBar Colorful

Hide
Type "cd project && export PS1='$ ' && clear"
Enter
Show

# show the program
Sleep 500ms
Type "cat main.al"
Sleep 400ms
Enter
Sleep 3s

# run it
Type "alang ."
Sleep 400ms
Enter

# --- story: answer the prompts -------------------------------------------

# first request: allow it
Wait+Screen@120s /Allow\?/
Sleep 2s
Type "y"
Sleep 500ms
Enter

# second request: wait for something only it shows, then deny it
Wait+Screen@120s /"rm /
Sleep 2.5s
Type "n"
Sleep 500ms
Enter

# --- end -----------------------------------------------------------------

# the shell prompt is back (vhs trims the trailing space of "$ ")
Wait+Line@120s /^\$\s*$/
Sleep 4s
