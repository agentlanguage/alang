# Filesystem tools. Run from the repository root:  alang examples/files.al
# The first half runs offline; the agents run when ANTHROPIC_API_KEY is set.
#
# fs(root) returns read-only tools confined to root: read_file, list_dir,
# find_files and grep. fs(root, write=True) adds write_file and edit_file.
# Paths outside root (including via .. or symlinks) are rejected.

repo = fs(".")
print([t.name for t in repo.tools])

# call the tools directly ...
print(repo.list_dir("examples"))
print(repo.find_files("*.go", path="llm"))
print(repo.read_file("README.md", end_line=1))
for hit in repo.grep("^func Test", glob="*_test.go", path="llm"):
    print(" ", hit)

# ... write to a scratch directory (created if missing) ...
scratch = fs("/tmp/alang-files-demo", write=True)
scratch.write_file("notes/todo.md", "- [ ] read the code\n- [ ] write docs\n")
scratch.edit_file("notes/todo.md", "- [ ] read", "- [x] read")
print(scratch.read_file("notes/todo.md"))

# ... or hand them to agents. A read-only explorer and a writer that may
# only touch the scratch directory:
agent explorer:
    """Answers questions about the code base."""
    system = "Explore the repository with your tools before answering. Cite file paths."
    tools = [repo]

agent scribe:
    system = "You write concise Markdown documentation files."
    tools = [repo.only("read_file", "find_files"), scratch.only("write_file")]

if env("ANTHROPIC_API_KEY"):
    print(explorer("Which builtins does the language have for concurrency, and where are they implemented?"))
    print(scribe("Read examples/*.al and write notes/examples.md with a one-line summary of each."))
    print(scratch.read_file("notes/examples.md"))
