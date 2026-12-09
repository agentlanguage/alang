; Identifiers

(identifier) @variable

((identifier) @constant
  (#match? @constant "^[A-Z][A-Z0-9_]*$"))

; Builtin functions and constructors

((identifier) @function.builtin
  (#any-of? @function.builtin
    "print" "repr" "str" "int" "float" "bool" "list" "dict" "type" "len"
    "range" "map" "pmap" "filter" "reduce" "sum" "min" "max" "sorted"
    "reversed" "enumerate" "zip" "any" "all" "flatten" "join" "split"
    "partial" "keys" "values" "items" "get" "abs" "round" "json"
    "parse_json" "read" "write" "env" "now" "sleep" "input" "load"
    "error" "assert" "exit" "agent" "tool" "swarm" "pipeline" "parallel"
    "distribute" "mcp" "fs" "bash" "llm" "race" "as_completed"))

; Function definitions and parameters

(function_definition
  name: (identifier) @function)

(parameter
  name: (identifier) @variable.parameter)

(lambda_parameter
  name: (identifier) @variable.parameter)

(keyword_argument
  name: (identifier) @variable.parameter)

; Decorators

(decorator) @attribute

(decorator
  (identifier) @attribute)

(decorator
  (call
    function: (identifier) @attribute))

; Function calls

(call
  function: (identifier) @function.call)

(call
  function: (attribute
    attribute: (identifier) @function.method.call))

((call
  function: (identifier) @function.builtin)
  (#any-of? @function.builtin
    "print" "repr" "str" "int" "float" "bool" "list" "dict" "type" "len"
    "range" "map" "pmap" "filter" "reduce" "sum" "min" "max" "sorted"
    "reversed" "enumerate" "zip" "any" "all" "flatten" "join" "split"
    "partial" "keys" "values" "items" "get" "abs" "round" "json"
    "parse_json" "read" "write" "env" "now" "sleep" "input" "load"
    "error" "assert" "exit" "agent" "tool" "swarm" "pipeline" "parallel"
    "distribute" "mcp" "fs" "bash" "llm" "race" "as_completed" "await"))

; Attributes

(attribute
  attribute: (identifier) @property)

; Type annotations

(type_annotation
  (identifier) @type)

; Literals

[
  (true)
  (false)
] @boolean

(none) @constant.builtin

(integer) @number

(float) @number.float

(comment) @comment

(string) @string

(escape_sequence) @string.escape

(escape_interpolation) @string.escape

(type_conversion) @string.special

; Docstrings

(program
  .
  (expression_statement
    (string) @string.documentation))

(function_definition
  body: (block
    .
    (expression_statement
      (string) @string.documentation)
    (_)))

; F-string interpolations and template tags

(interpolation
  "{" @punctuation.special
  "}" @punctuation.special) @embedded

(template_for
  "{for" @keyword.control
  "in" @keyword.control
  "}" @punctuation.special)

(template_if
  "{if" @keyword.control
  "}" @punctuation.special)

(template_elif
  "{elif" @keyword.control
  "}" @punctuation.special)

(template_else
  "{else}" @keyword.control)

(template_end) @keyword.control

; Operators

[
  "|>"
  "+"
  "-"
  "*"
  "/"
  "//"
  "%"
  "**"
  "|"
  "=="
  "!="
  "<"
  "<="
  ">"
  ">="
  "="
  "->"
  "and"
  "or"
  "not"
  "in"
  "not in"
  "is"
  "is not"
] @operator

; Keywords

[
  "def"
  "lambda"
] @keyword.function

[
  "if"
  "elif"
  "else"
  "for"
  "in"
] @keyword.conditional

(for_statement
  "for" @keyword.repeat
  "in" @keyword.repeat)

(for_in_clause
  "for" @keyword.repeat
  "in" @keyword.repeat)

[
  "return"
] @keyword.return

[
  "try"
  "except"
] @keyword.exception

(pass_statement) @keyword

[
  "spawn"
] @keyword.coroutine

(await_expression
  "await" @keyword.coroutine)

; Punctuation

[
  "("
  ")"
  "["
  "]"
  "{"
  "}"
] @punctuation.bracket

[
  ","
  ":"
  "."
] @punctuation.delimiter

"@" @punctuation.special
