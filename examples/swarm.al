# Agent swarms. Needs ANTHROPIC_API_KEY.

@agent
def optimist():
    system = "You argue for the idea. Two sentences."
    model = "claude-sonnet-5"

@agent
def skeptic():
    system = "You argue against the idea. Two sentences."
    model = "claude-sonnet-5"

@agent
def judge():
    system = "You weigh the arguments and give a one-paragraph verdict."

# parallel: every member gets the same input; combine merges the results
@swarm
def debate():
    agents = [optimist, skeptic]
    mode = "parallel"
    combine = judge

print(debate("Should we rewrite our backend in Rust?"))

# pipeline: each member's output is the next member's input
@agent
def outliner():
    system = "Turn the topic into a five-point outline, one line per point."
@agent
def writer():
    system = "Expand the input into prose of at most 150 words."

blog = pipeline(outliner, writer)
print(blog("Why functional languages suit agent orchestration"))

# supervisor: the lead delegates to the workers, which it sees as tools
@agent
def researcher():
    """Finds facts about a topic."""
    system = "You list at most five key facts, one line each."
@agent
def lead():
    system = "Delegate research to your team once, then write the final answer yourself."

team = supervisor(lead, researcher, writer)
print(team("Write a 100-word explainer on the Model Context Protocol."))

# fan out with spawn, fan in with await
topics = ["tides", "rainbows", "auroras"]
texts = await [spawn writer(f"Explain {t} to a ten-year-old in two sentences.") for t in topics]
for t, text in zip(topics, texts):
    print(f"## {t}\n{text}\n")

# or hedge across providers: keep whichever model answers first (needs GEMINI_API_KEY too)
print(race(spawn optimist("Is tea better than coffee?"), spawn optimist.with(model="gemini-pro-latest")("Is tea better than coffee?")))
