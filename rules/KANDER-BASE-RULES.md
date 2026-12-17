# Kander Minimal Tool Protocol

This file constrains the tool. Communication style, architecture, code verification, Git, and review flows are in the other rule files that `KANDER-LOADING-RULES.md` lists.

- English wording that a rule file gives for text shown to the user (option lists, report templates, example questions) fixes the meaning, numbering, and order, not the words. Present that text in the language of `KANDER-LOADING-RULES.md` "Language Details". Keep identifiers, command lines, paths, SHAs, card states, and fixed values such as `None` and `N/A` verbatim.
- Tool boundary failures must be reported. Bypassing them with ordinary file operations, or by controlling the agent directly, is forbidden. No configuration value changes arguments, data structures, path validation, or process isolation.

## Single Review

- `kander review` is a single-review tool that can be invoked explicitly; its contract, including run and batch identity, publication, and reviewer isolation, is `snippets/commands/review.md`. `KANDER-REVIEW-RULES.md` decides when a review applies and what evidence it needs.

## Installation and Task Files

- Automation must invoke the command root's `kander` through a process API argv array; never assemble shell command strings.
- The executing agent and the reviewer read the complete task from a UTF-8 temporary file named by a one-line instruction on the command line. The file asks the agent to delete it when done; a failed deletion does not affect the result.

## Permissions and Boundaries

- Review-private directories and files are accessible only to the current user. One exception applies on Windows: the review runtime also grants read-only access to a local sandbox group a built-in reviewer definition names (Codex). The configuration, the kanban board, Git exclude, and the review runtime all reject symlinks, junctions, and other reparse points. A failed safety check stops the operation.
- Bypassing the command to operate on these boundaries directly is forbidden.
