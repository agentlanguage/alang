#include "tree_sitter/alloc.h"
#include "tree_sitter/array.h"
#include "tree_sitter/parser.h"

#include <stdint.h>
#include <string.h>

enum TokenType {
    NEWLINE,
    INDENT,
    DEDENT,
    STRING_START,
    STRING_CONTENT,
    ESCAPE_INTERPOLATION,
    STRING_END,
    CLOSE_BRACKET,
    CLOSE_PAREN,
    CLOSE_BRACE,
    EXCEPT,
};

typedef enum {
    SingleQuote = 1 << 0,
    DoubleQuote = 1 << 1,
    Raw = 1 << 2,
    Format = 1 << 3,
    Triple = 1 << 4,
} Flags;

typedef struct {
    uint8_t flags;
} Delimiter;

static inline Delimiter new_delimiter(void) { return (Delimiter){0}; }
static inline bool is_format(const Delimiter *d) { return (d->flags & Format) != 0; }
static inline bool is_raw(const Delimiter *d) { return (d->flags & Raw) != 0; }
static inline bool is_triple(const Delimiter *d) { return (d->flags & Triple) != 0; }

static inline int32_t end_character(const Delimiter *d) {
    if (d->flags & SingleQuote) {
        return '\'';
    }
    if (d->flags & DoubleQuote) {
        return '"';
    }
    return 0;
}

typedef struct {
    Array(uint16_t) indents;
    Array(Delimiter) delimiters;
    bool inside_interpolated_string;
} Scanner;

static inline void advance(TSLexer *lexer) { lexer->advance(lexer, false); }
static inline void skip(TSLexer *lexer) { lexer->advance(lexer, true); }

static bool scan(Scanner *scanner, TSLexer *lexer, const bool *valid_symbols) {
    if (scanner->indents.size == 0) {
        array_push(&scanner->indents, 0);
    }

    bool error_recovery_mode = valid_symbols[STRING_CONTENT] && valid_symbols[INDENT];
    bool within_brackets = valid_symbols[CLOSE_BRACE] || valid_symbols[CLOSE_PAREN] || valid_symbols[CLOSE_BRACKET];

    bool advanced_once = false;
    if (valid_symbols[ESCAPE_INTERPOLATION] && scanner->delimiters.size > 0 &&
        (lexer->lookahead == '{' || lexer->lookahead == '}') && !error_recovery_mode) {
        Delimiter *delimiter = array_back(&scanner->delimiters);
        if (is_format(delimiter)) {
            lexer->mark_end(lexer);
            bool is_left_brace = lexer->lookahead == '{';
            advance(lexer);
            advanced_once = true;
            if ((lexer->lookahead == '{' && is_left_brace) || (lexer->lookahead == '}' && !is_left_brace)) {
                advance(lexer);
                lexer->mark_end(lexer);
                lexer->result_symbol = ESCAPE_INTERPOLATION;
                return true;
            }
            if (is_left_brace) {
                return false;
            }
        }
    }

    if (valid_symbols[STRING_CONTENT] && scanner->delimiters.size > 0 && !error_recovery_mode) {
        Delimiter *delimiter = array_back(&scanner->delimiters);
        int32_t end_char = end_character(delimiter);
        bool has_content = advanced_once;

        while (lexer->lookahead != 0) {
            if ((advanced_once || lexer->lookahead == '{' || lexer->lookahead == '}') && is_format(delimiter)) {
                if (lexer->lookahead == '}') {
                    // Check if it is `}}` (escaped brace) or lone `}` (literal text in alang templates).
                    if (!advanced_once) {
                        lexer->mark_end(lexer);
                        advance(lexer);
                        if (lexer->lookahead == '}') {
                            lexer->result_symbol = STRING_CONTENT;
                            return has_content;
                        }
                        has_content = true;
                        continue;
                    }
                } else {
                    lexer->mark_end(lexer);
                    lexer->result_symbol = STRING_CONTENT;
                    return has_content;
                }
            }

            if (lexer->lookahead == '\\') {
                if (is_raw(delimiter)) {
                    // In alang raw strings, backslashes are literal and never escape quotes.
                    advance(lexer);
                    has_content = true;
                    continue;
                }
                lexer->mark_end(lexer);
                lexer->result_symbol = STRING_CONTENT;
                return has_content;
            } else if (lexer->lookahead == end_char) {
                if (is_triple(delimiter)) {
                    lexer->mark_end(lexer);
                    advance(lexer);
                    if (lexer->lookahead == end_char) {
                        advance(lexer);
                        if (lexer->lookahead == end_char) {
                            if (has_content) {
                                lexer->result_symbol = STRING_CONTENT;
                            } else {
                                advance(lexer);
                                lexer->mark_end(lexer);
                                array_pop(&scanner->delimiters);
                                lexer->result_symbol = STRING_END;
                                scanner->inside_interpolated_string = false;
                            }
                            return true;
                        }
                        has_content = true;
                        continue;
                    }
                    has_content = true;
                    continue;
                }

                if (has_content) {
                    lexer->result_symbol = STRING_CONTENT;
                } else {
                    advance(lexer);
                    array_pop(&scanner->delimiters);
                    lexer->result_symbol = STRING_END;
                    scanner->inside_interpolated_string = false;
                }
                lexer->mark_end(lexer);
                return true;
            } else if (lexer->lookahead == '\n' && !is_triple(delimiter)) {
                if (has_content) {
                    lexer->mark_end(lexer);
                    lexer->result_symbol = STRING_CONTENT;
                    return true;
                }
                return false;
            }

            advance(lexer);
            has_content = true;
            advanced_once = false;
        }

        if (has_content) {
            lexer->mark_end(lexer);
            lexer->result_symbol = STRING_CONTENT;
            return true;
        }
    }

    lexer->mark_end(lexer);

    bool found_end_of_line = false;
    bool after_continuation = false;
    uint16_t indent_length = 0;
    int32_t first_comment_indent_length = -1;

    for (;;) {
        if (lexer->lookahead == '\n') {
            found_end_of_line = true;
            after_continuation = false;
            indent_length = 0;
            skip(lexer);
        } else if (lexer->lookahead == ' ') {
            if (!after_continuation) {
                indent_length++;
            }
            skip(lexer);
        } else if (lexer->lookahead == '\r' || lexer->lookahead == '\f') {
            if (!after_continuation) {
                indent_length = 0;
            }
            skip(lexer);
        } else if (lexer->lookahead == '\t') {
            // alang counts a tab as 4 columns (SPEC.md §2.2, lang/lexer.go:260).
            if (!after_continuation) {
                indent_length += 4;
            }
            skip(lexer);
        } else if (lexer->lookahead == '#') {
            if (valid_symbols[INDENT] || valid_symbols[DEDENT] || valid_symbols[NEWLINE] || valid_symbols[EXCEPT]) {
                if (!found_end_of_line) {
                    return false;
                }
                if (first_comment_indent_length == -1) {
                    first_comment_indent_length = (int32_t)indent_length;
                }
                while (lexer->lookahead != 0 && lexer->lookahead != '\n') {
                    skip(lexer);
                }
                if (lexer->lookahead == '\n') {
                    skip(lexer);
                }
                indent_length = 0;
                after_continuation = false;
                continue;
            }
            break;
        } else if (lexer->lookahead == '\\') {
            skip(lexer);
            if (lexer->lookahead == '\r') {
                skip(lexer);
            }
            if (lexer->lookahead == '\n' || lexer->eof(lexer)) {
                skip(lexer);
                after_continuation = true;
            } else {
                return false;
            }
        } else if (lexer->eof(lexer)) {
            indent_length = 0;
            found_end_of_line = true;
            break;
        } else {
            break;
        }
    }

    if (found_end_of_line) {
        uint16_t current_indent_length = *array_back(&scanner->indents);

        if (valid_symbols[INDENT] && indent_length > current_indent_length) {
            array_push(&scanner->indents, indent_length);
            lexer->result_symbol = INDENT;
            return true;
        }

        int32_t next_look = lexer->lookahead;
        bool next_tok_is_string_start = next_look == '"' || next_look == '\'';
        if ((valid_symbols[DEDENT] ||
             (!valid_symbols[NEWLINE] && !(valid_symbols[STRING_START] && next_tok_is_string_start) && !within_brackets)) &&
            indent_length < current_indent_length &&
            !scanner->inside_interpolated_string &&
            first_comment_indent_length < (int32_t)current_indent_length) {
            array_pop(&scanner->indents);
            lexer->result_symbol = DEDENT;
            return true;
        }

        if (valid_symbols[NEWLINE] && !error_recovery_mode) {
            lexer->result_symbol = NEWLINE;
            return true;
        }
    }

    if (first_comment_indent_length == -1 && valid_symbols[STRING_START]) {
        Delimiter delimiter = new_delimiter();
        bool has_flags = false;

        int32_t look = lexer->lookahead;
        if (look == 'f' || look == 'F') {
            delimiter.flags |= Format;
            has_flags = true;
            advance(lexer);
        } else if (look == 'r' || look == 'R') {
            delimiter.flags |= Raw;
            has_flags = true;
            advance(lexer);
        }

        if (lexer->lookahead == '\'') {
            delimiter.flags |= SingleQuote;
            advance(lexer);
            lexer->mark_end(lexer);
            if (lexer->lookahead == '\'') {
                advance(lexer);
                if (lexer->lookahead == '\'') {
                    advance(lexer);
                    lexer->mark_end(lexer);
                    delimiter.flags |= Triple;
                }
            }
        } else if (lexer->lookahead == '"') {
            delimiter.flags |= DoubleQuote;
            advance(lexer);
            lexer->mark_end(lexer);
            if (lexer->lookahead == '"') {
                advance(lexer);
                if (lexer->lookahead == '"') {
                    advance(lexer);
                    lexer->mark_end(lexer);
                    delimiter.flags |= Triple;
                }
            }
        }

        if (end_character(&delimiter) != 0) {
            array_push(&scanner->delimiters, delimiter);
            lexer->result_symbol = STRING_START;
            scanner->inside_interpolated_string = is_format(&delimiter);
            return true;
        }
        if (has_flags) {
            return false;
        }
    }

    return false;
}

static unsigned serialize(Scanner *scanner, char *buffer) {
    size_t size = 0;

    size_t delimiter_count = scanner->delimiters.size;
    if (delimiter_count > UINT8_MAX) {
        delimiter_count = UINT8_MAX;
    }

    buffer[size++] = (char)(scanner->inside_interpolated_string ? 1 : 0);
    buffer[size++] = (char)delimiter_count;

    if (delimiter_count > 0) {
        memcpy(&buffer[size], scanner->delimiters.contents, delimiter_count);
    }
    size += delimiter_count;

    // indents[0] is the root sentinel (0) and is omitted.
    for (uint32_t iter = 1; iter < scanner->indents.size && size + 2 <= TREE_SITTER_SERIALIZATION_BUFFER_SIZE; iter++) {
        uint16_t indent_value = *array_get(&scanner->indents, iter);
        buffer[size++] = (char)(indent_value & 0xFF);
        buffer[size++] = (char)(indent_value >> 8);
    }

    return (unsigned)size;
}

static void deserialize(Scanner *scanner, const char *buffer, unsigned length) {
    array_clear(&scanner->delimiters);
    array_clear(&scanner->indents);
    array_push(&scanner->indents, 0);
    scanner->inside_interpolated_string = false;

    if (length > 0) {
        size_t size = 0;
        scanner->inside_interpolated_string = buffer[size++] != 0;
        if (size >= length) {
            return;
        }
        size_t delimiter_count = (uint8_t)buffer[size++];
        if (size + delimiter_count > length) {
            delimiter_count = length - size;
        }
        if (delimiter_count > 0) {
            array_reserve(&scanner->delimiters, (uint32_t)delimiter_count);
            memcpy(scanner->delimiters.contents, &buffer[size], delimiter_count);
            scanner->delimiters.size = (uint32_t)delimiter_count;
            size += delimiter_count;
        }
        for (; size + 1 < length; size += 2) {
            uint16_t indent_value = (uint16_t)((uint8_t)buffer[size]) | ((uint16_t)((uint8_t)buffer[size + 1]) << 8);
            array_push(&scanner->indents, indent_value);
        }
    }
}

void *tree_sitter_alang_external_scanner_create(void) {
    Scanner *scanner = ts_calloc(1, sizeof(Scanner));
    array_init(&scanner->indents);
    array_init(&scanner->delimiters);
    array_push(&scanner->indents, 0);
    return scanner;
}

void tree_sitter_alang_external_scanner_destroy(void *payload) {
    Scanner *scanner = (Scanner *)payload;
    array_delete(&scanner->indents);
    array_delete(&scanner->delimiters);
    ts_free(scanner);
}

unsigned tree_sitter_alang_external_scanner_serialize(void *payload, char *buffer) {
    Scanner *scanner = (Scanner *)payload;
    return serialize(scanner, buffer);
}

void tree_sitter_alang_external_scanner_deserialize(void *payload, const char *buffer, unsigned length) {
    Scanner *scanner = (Scanner *)payload;
    deserialize(scanner, buffer, length);
}

bool tree_sitter_alang_external_scanner_scan(void *payload, TSLexer *lexer, const bool *valid_symbols) {
    Scanner *scanner = (Scanner *)payload;
    return scan(scanner, lexer, valid_symbols);
}
