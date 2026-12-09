# Error handling. Runs without an API key; swap the fake calls for agents
# and the shape stays the same.

# error() raises an error; try/except catches it. Like if, a try evaluates
# to the branch it takes, so it can be the value of a function.
def parse_age(text):
    try:
        age = int(text)
    except:
        error("not a number:", repr(text))
    if age < 0:
        error("age can't be negative:", age)
    age

for text in ["42", "abc", "-1"]:
    try:
        print(text, "->", parse_age(text))
    except e:
        print(text, "->", e)

# add context and raise again: the caller sees where it went wrong
def load_user(raw):
    try:
        user = parse_json(raw)
    except e:
        error("load_user: bad JSON:", e)
    {"name": user.name, "age": parse_age(str(user.age))}

print(load_user('{"name": "Ada", "age": 36}'))
try:
    load_user("{name: Ada}")
except e:
    print(e)

# retry with backoff. Models and tools fail now and then (rate limits,
# timeouts), so retrying is often the right answer. f gets the attempt
# number here only so the fake call can fail twice and then succeed.
def retry(f, times=3, attempt=1):
    try:
        f(attempt)
    except e:
        if attempt >= times:
            error(f"gave up after {times} attempts: {e}")
        print(f"attempt {attempt} failed ({e}); retrying")
        sleep(0.05 * attempt)
        retry(f, times, attempt + 1)

def flaky_call(attempt):
    if attempt < 3:
        error("rate limited")
    f"ok on attempt {attempt}"

print(retry(flaky_call))

# fall back through a list of options, e.g. the same question to
# different models:
#
#   first_success([
#       lambda: writer(q),
#       lambda: writer.copy(model="gemini-4-neon")(q),
#   ])
def first_success(options, failures=[]):
    if not options:
        error("everything failed:", join(failures, "; "))
    try:
        options[0]()
    except e:
        first_success(options[1:], failures + [e])

def primary():
    error("primary is down")

def backup():
    "answer from the backup"

print(first_success([primary, backup]))

# models don't always return valid JSON: catch the parse error and ask
# again, telling the model what went wrong
def ask_json(ask, prompt, tries=2):
    reply = ask(prompt)
    try:
        parse_json(reply)
    except e:
        if tries <= 1:
            error("no valid JSON after retrying:", e)
        retry_prompt = f"""
            {prompt}

            Your reply was not valid JSON ({e}). Reply with JSON only.
            """
        ask_json(ask, retry_prompt, tries - 1)

def fake_model(prompt):
    if "not valid JSON" in prompt:
        '{"sentiment": "positive"}'
    else:
        "Sure! {sentiment: positive}"

print(ask_json(fake_model, "Classify the sentiment of: I love it").sentiment)
