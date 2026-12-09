# alang for VS Code and Antigravity

This extension adds syntax highlighting and editor support for
[alang](https://github.com/agentlanguage/alang) (`.al` files). It works in
VS Code and in VS Code forks such as Google Antigravity.

It provides:

* A TextMate grammar (`source.alang`). It covers keywords, `spawn`/`await`,
  agent, swarm and MCP definitions and their settings, decorators,
  builtins, the `|>` pipe and the other operators. It also handles plain,
  raw and triple-quoted strings, docstrings, and f-string templates: `{expr}`,
  `{expr!r}`, `{for ...}`, `{if ...}`, `{elif ...}`, `{else}`, `{end}`, and
  the `{{`/`}}` escapes.
* Language configuration: `#` comments, bracket and quote auto-closing,
  indentation after a line ending in `:`, and indentation-based folding.

There is no runtime code and there are no dependencies.

## Install in Antigravity

### Option 1: install from a VSIX (recommended)

```sh
cd editors/vscode
npx @vscode/vsce package     # writes alang-0.1.0.vsix
```

In Antigravity, open the Command Palette (Cmd+Shift+P), run
**Extensions: Install from VSIX...**, and pick `alang-0.1.0.vsix`. You can
also install it from the command line:

```sh
"/Applications/Antigravity IDE.app/Contents/Resources/app/bin/antigravity-ide" \
  --install-extension editors/vscode/alang-0.1.0.vsix
```

### Option 2: link the folder into the extensions directory

The IDE loads unpacked extensions from its extensions directory. The folder
name has to be `publisher.name-version`:

```sh
# Antigravity IDE (data folder ~/.antigravity-ide)
ln -s "$PWD/editors/vscode" ~/.antigravity-ide/extensions/agentlanguage.alang-0.1.0

# older Antigravity builds used ~/.antigravity instead
ln -s "$PWD/editors/vscode" ~/.antigravity/extensions/agentlanguage.alang-0.1.0

# VS Code
ln -s "$PWD/editors/vscode" ~/.vscode/extensions/agentlanguage.alang-0.1.0
```

Restart the IDE, or run **Developer: Reload Window**. If you edit the
grammar, reload the window to see the changes. To find the right directory
for another fork, look for the `dataFolderName` in the fork's
`Contents/Resources/app/product.json`. The extensions directory is
`~/<dataFolderName>/extensions`.

## Development

`sample.al` uses most of the syntax. Open it and run
**Developer: Inspect Editor Tokens and Scopes** to check how a token is
scoped.
