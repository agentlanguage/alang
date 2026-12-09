# MCP servers are built in. Needs ANTHROPIC_API_KEY and npx.
# (Files and shell commands don't need MCP: see fs() and bash in examples/files.)

memory = mcp(
    command="npx",
    args=["-y", "@modelcontextprotocol/server-memory"],
    env={"MEMORY_FILE_PATH": "/tmp/alang-mcp-memory.json"},
)

# a server is a toolset: list its tools, call one as memory.tool_name(...),
# select some with memory.only(...), or hand all of them to an agent
print([t.name for t in memory.tools])

archivist = agent(
    instructions="""
        You keep a knowledge graph with your tools.
        Store facts as entities, relations and observations.
        """,
    tools=[memory],
)

print(archivist(
    "Remember: Ada Lovelace wrote the first published program, for Babbage's Analytical Engine.",
))
print(archivist(
    "What do you know about Ada Lovelace? Answer from the graph only.",
))

# remote servers over streamable HTTP:
#
# docs = mcp(
#     url="https://example.com/mcp",
#     headers={"Authorization": f"Bearer {env('DOCS_TOKEN')}"},
# )
