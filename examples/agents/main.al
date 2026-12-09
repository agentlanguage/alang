# Agents with tools. Needs ANTHROPIC_API_KEY.

@tool
def word_count(text: str) -> int:
    """Counts the words in a text.

    Args:
        text: the text to count
    """
    return len(text.split())

@tool
def today() -> str:
    "Returns today's date."
    return now("2006-01-02")

# instructions can be a function; it's re-rendered on every run
def editor_instructions(prompt):
    return f"""
    You are a meticulous editor. Today is {now("Monday, January 2")}.
    {if len(prompt) > 2000}
    The text is long: focus on structure before style.
    {end}
    Use word_count to check length limits.
    """

editor = agent(
    description="Tightens prose to a word limit.",
    instructions=editor_instructions,
    tools=[word_count, today],
    effort="medium",
)

draft = """
    Agents are programs that use a language model in a loop, deciding which
    tools to call based on what they observe, until the task is complete.
    """

# keyword arguments become tagged context sections in the prompt
rewritten = editor(
    "Rewrite the text in under 20 words for the audience.",
    text=draft,
    audience="engineers",
)
print(rewritten)

# .chat keeps history across calls; plain calls are stateless
editor.chat("Remember: my name is Ada.")
print(editor.chat("What's my name?"))

# .copy returns a modified copy
terse = editor.copy(
    name="terse",
    instructions="Answer in five words or fewer.",
)
print(terse("What is an agent?"))
