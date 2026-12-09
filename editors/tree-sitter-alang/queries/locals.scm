; Scopes

[
  (program)
  (function_definition)
  (lambda)
  (list_comprehension)
  (dictionary_comprehension)
  (generator_expression)
  (template_for)
] @local.scope

; Definitions

(function_definition
  name: (identifier) @local.definition.function)

(assignment
  left: (target_list
    (identifier) @local.definition.var))

(parameter
  name: (identifier) @local.definition.parameter)

(lambda_parameter
  name: (identifier) @local.definition.parameter)

(for_statement
  left: (target_list
    (identifier) @local.definition.var))

(for_in_clause
  left: (target_list
    (identifier) @local.definition.var))

(template_for
  left: (target_list
    (identifier) @local.definition.var))

(except_clause
  name: (identifier) @local.definition.var)

; References

(identifier) @local.reference
