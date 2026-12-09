[
  (function_definition)
  (if_statement)
  (elif_clause)
  (else_clause)
  (for_statement)
  (try_statement)
  (except_clause)
  (list)
  (dict)
  (argument_list)
  (parameters)
  (parenthesized_expression)
  (list_comprehension)
  (dictionary_comprehension)
] @indent.begin

[
  (elif_clause)
  (else_clause)
  (except_clause)
  "]"
  ")"
  "}"
] @indent.branch

[
  (return_statement)
  (pass_statement)
] @indent.dedent

[
  (comment)
  (string)
] @indent.ignore
