# Agent swarms. Needs ANTHROPIC_API_KEY.

optimist = agent(
    instructions="You argue for the idea. Two sentences.",
    model="claude-opus-5",
)

skeptic = agent(
    instructions="You argue against the idea. Two sentences.",
    model="claude-opus-5",
)

judge = agent(
    instructions="You weigh the arguments and give a one-paragraph verdict.",
)

# parallel: every member gets the same input; combine merges the results
debate = swarm(
    agents=[optimist, skeptic],
    mode="parallel",
    combine=judge,
)

print(debate("Should we rewrite our backend in Rust?"))

# pipeline: each member's output is the next member's input
outliner = agent(
    instructions="Turn the topic into a five-point outline, one line per point.",
)
writer = agent(
    instructions="Expand the input into prose of at most 150 words.",
)

blog = swarm(
    agents=[outliner, writer],
    mode="pipeline",
)
print(blog("Why functional languages suit agent orchestration"))

# delegation: a lead that has other agents as tools hands them work
researcher = agent(
    description="Finds facts about a topic.",
    instructions="You list at most five key facts, one line each.",
)
team = agent(
    instructions="Delegate research to your team once, then write the final answer yourself.",
    tools=[researcher, writer],
)

print(team("Write a 100-word explainer on the Model Context Protocol."))

# fan out with spawn, fan in with await
topics = ["tides", "rainbows", "auroras"]
texts = await [
    spawn writer(f"Explain {t} to a ten-year-old in two sentences.")
    for t in topics
]
for t, text in zip(topics, texts):
    print(f"## {t}\n{text}\n")

# or hedge across providers: keep whichever model answers first
# (needs GEMINI_API_KEY too)
question = "Is tea better than coffee?"
gemini = optimist.copy(model="gemini-4-hydrogen")
print(race(
    spawn optimist(question),
    spawn gemini(question),
))
