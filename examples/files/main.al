# Built-in file and shell tools; no MCP server needed.
# Run from the repository root:  alang examples/files
# The first half runs offline; the agents run when ANTHROPIC_API_KEY is set.
#
# fs(root) returns read-only tools confined to root: read_file, list_dir,
# find_files and grep. fs(root, write=True) adds write_file and edit_file.
# Paths outside root (including via .. or symlinks) are rejected.
#
# bash runs a shell command and returns its output (with the exit status
# when it isn't 0). It is not confined, so an agent asks on the terminal
# before each command it runs and each file it writes; see the scribe and
# tester below.

repo = fs(".")
print([t.name for t in repo.tools])

# call the tools directly ...
print(repo.list_dir("examples"))
print(repo.find_files("*.go", path="internal/llm"))
print(repo.read_file("README.md", end_line=1))

tests = repo.grep(
    "^func Test",
    glob="*_test.go",
    path="internal/llm",
)
for hit in tests:
    print(" ", hit)

# ... write to a scratch directory (created if missing) ...
scratch = fs("/tmp/alang-files-demo", write=True)
scratch.write_file(
    "notes/todo.md",
    "- [ ] read the code\n- [ ] write docs\n",
)
scratch.edit_file("notes/todo.md", "- [ ] read", "- [x] read")
print(scratch.read_file("notes/todo.md"))

print(bash("git log --oneline | head -3"))
print(bash("ls missing-file"))
sh = bash.copy(cwd="/tmp/alang-files-demo", timeout=10)
print(sh("find . -type f"))

# ... or hand them to agents. A read-only explorer and a writer that may
# only touch the scratch directory:
explorer = agent(
    description="Answers questions about the code base.",
    instructions="""
        Explore the repository with your tools before answering.
        Cite file paths.
        """,
    tools=[repo],
)

# writing files asks, but this scribe may only write in the scratch
# folder, so its approver allows every call
scribe = agent(
    instructions="You write concise Markdown documentation files.",
    tools=[
        repo.only("read_file", "find_files"),
        scratch.only("write_file"),
    ],
    approver=lambda req: True,
)

# a tester that can run commands. Its approver allows go test and denies
# anything else, with a reason the agent sees.
def only_go_test(req):
    if req.input.command.startswith("go test"):
        return True
    return {"allow": False, "message": "You may only run go test."}

tester = agent(
    instructions="You run the Go tests and summarize failures in one short paragraph.",
    tools=[
        bash.copy(timeout=300),
        repo.only("read_file", "grep"),
    ],
    approver=only_go_test,
)

if env("ANTHROPIC_API_KEY"):
    print(explorer(
        "Which builtins does the language have for concurrency, and where are they implemented?",
    ))
    print(scribe(
        "Read examples/*/main.al and write notes/examples.md with a one-line summary of each.",
    ))
    print(scratch.read_file("notes/examples.md"))
    print(tester("Run go test ./internal/llm and report the result."))
