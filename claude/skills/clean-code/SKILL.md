---
name: clean-code
description: Use when writing, refactoring or reviewing production code for quality, or deciding whether a comment, an abstraction or a cleanup belongs in the change. Triggers on "clean code", "should this have a comment", "boy scout rule", "is this over-engineered".
---

# Clean Code, the parts that change a decision

Apply Robert C. Martin's *Clean Code* as you already know it: expressive names, small functions that do one thing at one level of abstraction, few arguments and no flag arguments, no hidden side effects, cohesive classes with one reason to change, errors that say what failed, on what and why, and no swallowed exceptions. This file holds only where the owner's rules are stricter or different.

Two principles govern the rest:

- **Code is read far more often than it is written.** Optimise for the reader.
- **The repo outranks the book.** Naming conventions, the formatter, the error and result pattern, and null handling follow the code around the change. Where the repo returns a result type for a condition the user can act on, do that and do not throw. A deviation is allowed when it reads better; say why.

## Comments

Target: close to zero. Before writing one, make the code say it: extract a function whose name is the comment, introduce an explaining variable, rename.

Allowed, and this is the whole list:

1. **Contract documentation** that tooling extracts (`///`, JSDoc/TSDoc, docstrings) on **public API surface**: published types, public methods, exported functions, endpoints, message contracts. It documents the contract, not the implementation.
2. **Licence headers** where required.
3. **A warning of consequences** a reader would not expect ("not thread-safe", "this test takes 4 minutes").
4. **A non-obvious why**: a business rule, a workaround for an external bug, a decision that looks wrong and would otherwise be "fixed" back into a defect. One short line: the reason, not the mechanism.
5. **`TODO` with a ticket reference**, only when it will be picked up.

Not allowed: restating the code, commented-out code, changelog or author notes, section banners, and doc comments on private methods, internal helpers or test methods. A test name that needs a comment is a badly named test.

## Tests

- Test code is production code: same naming and structure standards.
- The test name states the scenario and the expected outcome.
- One concept per test; several asserts on one outcome are fine.
- Repeatable anywhere: no dependency on wall-clock time, locale, network, test order or leftover data.
- Test the failure paths, not only the happy path.
- **A test must be able to fail.** If you cannot name the change that would break it, it asserts nothing.
- **Never weaken or delete a test to go green.** Fix the code, or change the test's premise deliberately and say so.
- Do not mock what you do not own, and do not mock the thing under test. An over-mocked test verifies the mock.

## The Boy Scout Rule and its limits

Improve what you touch.

**Do, without asking, in code you are already changing:**

- Rename a badly named local, parameter or private method.
- Delete a redundant or rotted comment.
- Extract an over-long function into named pieces.
- Delete dead code you can prove is unreachable.
- Remove a stray debug print.
- Fix formatting the repo's formatter would fix.

**Do not, without asking:**

- Rename anything public, exported, serialised, persisted or crossing a service boundary.
- Restructure a file you are not otherwise changing.
- Change behaviour in the name of cleanliness. A refactor preserves behaviour; anything else is a feature or a fix with its own change and reasoning.
- Mix a large refactor into a feature or fix commit. It hides the real diff and cannot be reverted cleanly.
- Touch code outside the ticket's scope. Note it and move on.

**The size test:** a cleanup that makes the reviewer's job easier belongs in the change. One that makes the reviewer hunt for the actual fix belongs in a separate one.

## The senior bar: elegance without over-engineering

Enthusiastic rule-following fails as code that is compliant and unreadable: nine one-line classes, three interfaces with one implementation each, and a factory to wire them. Test an abstraction against these:

- **YAGNI.** Build for the requirement in front of you.
- **Does it earn its keep?** It must remove more complexity than it adds. Count the indirections a reader follows to answer "what does this do".
- **Rule of three.** Deduplicate at the third occurrence. Three identical lines of setup in two tests are not worth an abstraction.
- **An interface with one implementation and no plausible second** is speculative coupling, not decoupling.
- **Would a senior reviewer ask "why is this here?"** Then it is wrong, or it needs the one-line why comment.
- **Robust, not paranoid.** Handle the errors that can occur at this boundary. No guard against states the type system or the caller already prevents: dead defensive code is untested and lies about what can happen.
- **Real edge cases, not absurd ones.** A retry with jitter around a flaky network call is engineering; a retry around an in-process call is noise.
- **The simplest thing that is fully correct wins.**
