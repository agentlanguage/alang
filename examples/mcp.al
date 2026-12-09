# MCP servers are built in. Needs ANTHROPIC_API_KEY and npx.
# (For local files, the native fs() tools in files.al need no server.)

mcp files:
    command = "npx"
    args = ["-y", "@modelcontextprotocol/server-filesystem", "."]

# call MCP tools directly ...
print(files.list_directory(path="."))

# ... or hand the whole server (or a subset) to an agent
agent librarian:
    system = "You answer questions about the files in the current directory."
    tools = files.only("list_directory", "read_text_file", "search_files")

print(librarian("What does this project do? Look at the README."))

# remote servers over streamable HTTP:
#
# mcp docs:
#     url = "https://example.com/mcp"
#     headers = {"Authorization": f"Bearer {env('DOCS_TOKEN')}"}
