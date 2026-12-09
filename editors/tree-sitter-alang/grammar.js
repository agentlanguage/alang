/**
 * @file Tree-sitter grammar for alang
 * @license MIT
 */

/// <reference types="tree-sitter-cli/dsl" />
// @ts-check

const PREC = {
  // Precedence order matches lang/parser.go and SPEC.md §3.5:
  // 1: |> (left)
  // 2: lambda, ternary (right)
  // 3: or (left)
  // 4: and (left)
  // 5: not (prefix)
  // 6: comparisons (chained)
  // 7: | (left)
  // 8: + - (left)
  // 9: * / // % (left)
  // 10: unary + -, spawn, await (prefix)
  // 11: ** (right)
  // 12: call, subscript, attribute (left)
  spawn: 0,
  pipe: 1,
  conditional: 2,
  or: 3,
  and: 4,
  not: 5,
  compare: 6,
  bitor: 7,
  plus: 8,
  times: 9,
  unary: 10,
  power: 11,
  call: 12,
};

module.exports = grammar({
  name: 'alang',

  extras: $ => [
    $.comment,
    /[\s\f\uFEFF\u2060\u200B]|\r?\n/,
    $.line_continuation,
  ],

  conflicts: $ => [
    [$._atom_no_parens, $.target_list],
  ],

  externals: $ => [
    $._newline,
    $._indent,
    $._dedent,
    $.string_start,
    $._string_content,
    $.escape_interpolation,
    $.string_end,

    // Tracked for lookahead context in the external scanner (never emitted).
    ']',
    ')',
    '}',
    'except',
  ],

  inline: $ => [
    $._statement,
    $._simple_statement,
    $._small_statement,
    $._compound_statement,
    $._identifier,
  ],

  word: $ => $.identifier,

  rules: {
    program: $ => repeat($._statement),

    _statement: $ => choice(
      $._simple_statement,
      $._compound_statement,
    ),

    _simple_statement: $ => seq(
      $._small_statement,
      $._newline,
    ),

    _small_statement: $ => choice(
      $.assignment,
      $.return_statement,
      $.pass_statement,
      $.expression_statement,
    ),

    assignment: $ => seq(
      field('left', $.target_list),
      '=',
      field('right', $._expression_or_list),
    ),

    target_list: $ => commaSep1($._identifier),

    return_statement: $ => seq(
      'return',
      optional($._expression_or_list),
    ),

    pass_statement: _ => 'pass',

    expression_statement: $ => $._expression_or_list,

    _expression_or_list: $ => choice(
      $._expression,
      $.expression_list,
    ),

    expression_list: $ => seq(
      $._expression,
      ',',
      optional(seq(commaSep1($._expression), optional(','))),
    ),

    _compound_statement: $ => choice(
      $.decorated_definition,
      $.function_definition,
      $.if_statement,
      $.for_statement,
      $.try_statement,
    ),

    decorated_definition: $ => seq(
      repeat1($.decorator),
      field('definition', $.function_definition),
    ),

    decorator: $ => seq(
      '@',
      $._expression,
      $._newline,
    ),

    function_definition: $ => seq(
      'def',
      field('name', $._identifier),
      field('parameters', $.parameters),
      optional(seq('->', field('return_type', $.type_annotation))),
      ':',
      field('body', $.block),
    ),

    parameters: $ => seq(
      '(',
      optional(commaSepTrailing($.parameter)),
      ')',
    ),

    parameter: $ => choice(
      seq('*', field('name', $._identifier)),
      seq(
        field('name', $._identifier),
        optional(seq(':', field('type', $.type_annotation))),
        optional(seq('=', field('default', $._ternary_expression))),
      ),
    ),

    type_annotation: $ => choice(
      $.string,
      seq(
        $._identifier,
        optional($.type_arguments),
        optional(seq('|', choice($.none, $.type_annotation))),
      ),
    ),

    type_arguments: $ => seq(
      '[',
      optional(commaSepTrailing(choice($.type_annotation, $.none))),
      ']',
    ),

    block: $ => choice(
      $._simple_statement,
      seq($._newline, $._indent, repeat1($._statement), $._dedent),
    ),

    if_statement: $ => seq(
      'if',
      field('condition', $._expression),
      ':',
      field('consequence', $.block),
      repeat($.elif_clause),
      optional($.else_clause),
    ),

    elif_clause: $ => seq(
      'elif',
      field('condition', $._expression),
      ':',
      field('consequence', $.block),
    ),

    else_clause: $ => seq(
      'else',
      ':',
      field('body', $.block),
    ),

    for_statement: $ => seq(
      'for',
      field('left', $.target_list),
      'in',
      field('right', $._expression),
      ':',
      field('body', $.block),
    ),

    try_statement: $ => seq(
      'try',
      ':',
      field('body', $.block),
      $.except_clause,
    ),

    except_clause: $ => seq(
      'except',
      optional(field('name', $._identifier)),
      ':',
      field('body', $.block),
    ),

    // ---- Expressions (stratified to match lang/parser.go) ----

    _expression: $ => choice(
      $.pipe_expression,
      $._ternary_expression,
    ),

    pipe_expression: $ => prec.left(PREC.pipe, seq(
      field('left', $._expression),
      '|>',
      field('right', $._ternary_expression),
    )),

    _ternary_expression: $ => choice(
      $.lambda,
      $.conditional_expression,
      $._or_expression,
    ),

    conditional_expression: $ => prec.right(PREC.conditional, seq(
      field('consequence', $._or_expression),
      'if',
      field('condition', $._or_expression),
      'else',
      field('alternative', $._ternary_expression),
    )),

    lambda: $ => prec.right(PREC.conditional, seq(
      'lambda',
      optional(field('parameters', $.lambda_parameters)),
      ':',
      field('body', $._ternary_expression),
    )),

    lambda_parameters: $ => commaSepTrailing($.lambda_parameter),

    lambda_parameter: $ => choice(
      seq('*', field('name', $._identifier)),
      seq(
        field('name', $._identifier),
        optional(seq('=', field('default', $._ternary_expression))),
      ),
    ),

    _or_expression: $ => choice(
      alias($.or_operator, $.boolean_operator),
      $._and_expression,
    ),

    or_operator: $ => prec.left(PREC.or, seq(
      field('left', $._or_expression),
      field('operator', 'or'),
      field('right', $._and_expression),
    )),

    _and_expression: $ => choice(
      alias($.and_operator, $.boolean_operator),
      $._not_expression,
    ),

    and_operator: $ => prec.left(PREC.and, seq(
      field('left', $._and_expression),
      field('operator', 'and'),
      field('right', $._not_expression),
    )),

    _not_expression: $ => choice(
      $.not_operator,
      $._comparison_expression,
    ),

    not_operator: $ => prec(PREC.not, seq(
      'not',
      field('argument', $._not_expression),
    )),

    _comparison_expression: $ => choice(
      $.comparison_operator,
      $._bitor_expression,
    ),

    comparison_operator: $ => prec.left(PREC.compare, seq(
      $._bitor_expression,
      repeat1(seq(
        field('operators', choice(
          '==',
          '!=',
          '<',
          '<=',
          '>',
          '>=',
          'in',
          alias(seq('not', 'in'), 'not in'),
          'is',
          alias(seq('is', 'not'), 'is not'),
        )),
        $._bitor_expression,
      )),
    )),

    _bitor_expression: $ => choice(
      alias($.bitor_operator, $.binary_operator),
      $._additive_expression,
    ),

    bitor_operator: $ => prec.left(PREC.bitor, seq(
      field('left', $._bitor_expression),
      field('operator', '|'),
      field('right', $._additive_expression),
    )),

    _additive_expression: $ => choice(
      alias($.additive_operator, $.binary_operator),
      $._multiplicative_expression,
    ),

    additive_operator: $ => prec.left(PREC.plus, seq(
      field('left', $._additive_expression),
      field('operator', choice('+', '-')),
      field('right', $._multiplicative_expression),
    )),

    _multiplicative_expression: $ => choice(
      alias($.multiplicative_operator, $.binary_operator),
      $._unary_expression,
    ),

    multiplicative_operator: $ => prec.left(PREC.times, seq(
      field('left', $._multiplicative_expression),
      field('operator', choice('*', '/', '//', '%')),
      field('right', $._unary_expression),
    )),

    _unary_expression: $ => choice(
      $.unary_operator,
      $.spawn_expression,
      $.await_expression,
      $._power_expression,
    ),

    unary_operator: $ => prec(PREC.unary, seq(
      field('operator', choice('-', '+')),
      field('argument', $._unary_expression),
    )),

    spawn_expression: $ => prec.right(PREC.spawn, seq(
      'spawn',
      field('expression', $._expression),
    )),

    // Soft-keyword `await`: prefix operator when followed by an operand start
    // (excluding `(`), otherwise parsed as identifier/call (e.g. `await(x, timeout=5)`).
    await_expression: $ => prec.dynamic(2, prec(PREC.unary, seq(
      'await',
      field('argument', $._await_operand),
    ))),

    _await_operand: $ => choice(
      $.spawn_expression,
      $.await_expression,
      $._power_no_parens,
    ),

    _power_no_parens: $ => choice(
      alias($._power_op_no_parens, $.binary_operator),
      $._postfix_no_parens,
    ),

    _power_op_no_parens: $ => prec.right(PREC.power, seq(
      field('left', $._postfix_no_parens),
      field('operator', '**'),
      field('right', $._unary_expression),
    )),

    _postfix_no_parens: $ => choice(
      alias($._call_no_parens, $.call),
      alias($._subscript_no_parens, $.subscript),
      alias($._attribute_no_parens, $.attribute),
      $._atom_no_parens,
    ),

    _call_no_parens: $ => prec.left(PREC.call, seq(
      field('function', $._postfix_no_parens),
      field('arguments', $.argument_list),
    )),

    _subscript_no_parens: $ => prec.left(PREC.call, seq(
      field('value', $._postfix_no_parens),
      '[',
      field('subscript', choice($._expression, $.slice)),
      ']',
    )),

    _attribute_no_parens: $ => prec.left(PREC.call, seq(
      field('object', $._postfix_no_parens),
      '.',
      field('attribute', $._identifier),
    )),

    _power_expression: $ => choice(
      alias($.power_operator, $.binary_operator),
      $._postfix_expression,
    ),

    power_operator: $ => prec.right(PREC.power, seq(
      field('left', $._postfix_expression),
      field('operator', '**'),
      field('right', $._unary_expression),
    )),

    _postfix_expression: $ => choice(
      $.call,
      $.subscript,
      $.attribute,
      $._primary_expression,
    ),

    call: $ => prec.left(PREC.call, seq(
      field('function', $._postfix_expression),
      field('arguments', $.argument_list),
    )),

    subscript: $ => prec.left(PREC.call, seq(
      field('value', $._postfix_expression),
      '[',
      field('subscript', choice($._expression, $.slice)),
      ']',
    )),

    slice: $ => seq(
      optional($._expression),
      ':',
      optional($._expression),
      optional(seq(':', optional($._expression))),
    ),

    attribute: $ => prec.left(PREC.call, seq(
      field('object', $._postfix_expression),
      '.',
      field('attribute', $._identifier),
    )),

    argument_list: $ => seq(
      '(',
      optional(choice(
        commaSepTrailing($._argument),
        $.generator_expression,
      )),
      ')',
    ),

    _argument: $ => choice(
      $._expression,
      $.list_splat,
      $.keyword_argument,
    ),

    list_splat: $ => seq('*', $._expression),

    keyword_argument: $ => seq(
      field('name', $._identifier),
      '=',
      field('value', $._expression),
    ),

    generator_expression: $ => seq(
      field('body', $._expression),
      $.for_in_clause,
      repeat($.if_clause),
    ),

    _primary_expression: $ => choice(
      $._atom_no_parens,
      $.parenthesized_expression,
    ),

    _atom_no_parens: $ => choice(
      $._identifier,
      $.integer,
      $.float,
      $.string,
      $.concatenated_string,
      $.true,
      $.false,
      $.none,
      $.list,
      $.list_comprehension,
      $.dict,
      $.dictionary_comprehension,
    ),

    parenthesized_expression: $ => seq('(', $._expression, ')'),

    list: $ => seq(
      '[',
      optional(commaSepTrailing(choice($._expression, $.list_splat))),
      ']',
    ),

    list_comprehension: $ => seq(
      '[',
      field('body', $._expression),
      $.for_in_clause,
      repeat($.if_clause),
      ']',
    ),

    dict: $ => seq(
      '{',
      optional(commaSepTrailing(choice($.pair, $.dictionary_splat))),
      '}',
    ),

    dictionary_comprehension: $ => seq(
      '{',
      field('key', $._expression),
      ':',
      field('value', $._expression),
      $.for_in_clause,
      repeat($.if_clause),
      '}',
    ),

    pair: $ => seq(
      field('key', $._expression),
      ':',
      field('value', $._expression),
    ),

    dictionary_splat: $ => seq('**', $._expression),

    for_in_clause: $ => seq(
      'for',
      field('left', $.target_list),
      'in',
      field('right', $._or_expression),
    ),

    if_clause: $ => seq(
      'if',
      $._or_expression,
    ),

    // ---- Strings and F-string Templates ----

    concatenated_string: $ => prec.right(seq($.string, repeat1($.string))),

    string: $ => seq(
      $.string_start,
      repeat($._fstring_part),
      $.string_end,
    ),

    _fstring_part: $ => choice(
      $.interpolation,
      $.template_for,
      $.template_if,
      $.string_content,
      $.escape_sequence,
      $.escape_interpolation,
    ),

    string_content: $ => prec.left(repeat1($._string_content)),

    escape_sequence: _ => token(prec(1, seq('\\', choice(/\r?\n/, /./)))),

    interpolation: $ => seq(
      '{',
      field('expression', $._expression),
      optional(field('conversion', $.type_conversion)),
      '}',
    ),

    type_conversion: _ => '!r',

    template_for: $ => seq(
      alias($._template_for_start, '{for'),
      field('left', $.target_list),
      'in',
      field('right', $._expression),
      '}',
      repeat($._fstring_part),
      $.template_end,
    ),

    template_if: $ => seq(
      alias($._template_if_start, '{if'),
      field('condition', $._expression),
      '}',
      repeat($._fstring_part),
      repeat($.template_elif),
      optional($.template_else),
      $.template_end,
    ),

    template_elif: $ => seq(
      alias($._template_elif_start, '{elif'),
      field('condition', $._expression),
      '}',
      repeat($._fstring_part),
    ),

    template_else: $ => seq(
      alias($._template_else_tag, '{else}'),
      repeat($._fstring_part),
    ),

    template_end: _ => token(seq('{', /[ \t\r\n]*/, 'end', /[ \t\r\n]*/, '}')),

    _template_for_start: _ => token(seq('{', /[ \t\r\n]*/, 'for', /[ \t\r\n]+/)),
    _template_if_start: _ => token(seq('{', /[ \t\r\n]*/, 'if', /[ \t\r\n]+/)),
    _template_elif_start: _ => token(seq('{', /[ \t\r\n]*/, 'elif', /[ \t\r\n]+/)),
    _template_else_tag: _ => token(seq('{', /[ \t\r\n]*/, 'else', /[ \t\r\n]*/, '}')),

    // ---- Terminals ----

    _identifier: $ => choice(
      $.identifier,
      alias('await', $.identifier),
    ),

    identifier: _ => /[_\p{L}][_\p{L}\p{Nd}]*/,

    true: _ => 'True',
    false: _ => 'False',
    none: _ => 'None',

    integer: _ => token(/[0-9][0-9_]*/),

    float: _ => token(choice(
      /[0-9][0-9_]*\.[0-9][0-9_]*(?:[eE][+-]?[0-9][0-9_]*)?/,
      /\.[0-9][0-9_]*(?:[eE][+-]?[0-9][0-9_]*)?/,
      /[0-9][0-9_]*[eE][+-]?[0-9][0-9_]*/,
    )),

    comment: _ => token(seq('#', /[^\r\n]*/)),

    line_continuation: _ => token(seq('\\', optional('\r'), '\n')),
  },
});

/**
 * Creates a rule to match one or more occurrences of `rule` separated by `,`.
 * @param {RuleOrLiteral} rule
 */
function commaSep1(rule) {
  return seq(rule, repeat(seq(',', rule)));
}

/**
 * Creates a rule to match one or more occurrences of `rule` separated by `,`
 * with an optional trailing `,`.
 * @param {RuleOrLiteral} rule
 */
function commaSepTrailing(rule) {
  return seq(rule, repeat(seq(',', rule)), optional(','));
}
