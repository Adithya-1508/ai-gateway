# AI Gateway — Engineering and Review Guidelines

## Project purpose

This repository is a hands-on learning project for building a reliable AI inference gateway in Go.

The developer implements, tests, investigates and refactors the application manually. Automated agents should provide review findings rather than independently modifying the implementation.

## Code review priorities

Prioritize defects that affect correctness, reliability, resource consumption, security and data integrity.

Pay particular attention to:

- HTTP request and response lifecycle correctness.
- Request validation and resource limits.
- Context cancellation and timeout propagation.
- HTTP response body closure and connection reuse.
- Error handling and HTTP status semantics.
- Concurrency safety and potential goroutine leaks.
- Streaming completeness and protocol correctness when streaming is introduced.
- Authentication and tenant isolation when multi-tenancy is introduced.
- Database transaction integrity and migration safety.
- Metrics accuracy and unbounded label cardinality.

## Testing requirements

Identify missing regression tests for consequential behaviour.

Do not treat test coverage percentages alone as evidence of correctness.

Do not report formatting or purely mechanical issues already enforced by CI unless they cause functional problems.

## Review output

For each substantive finding, explain:

- The affected file and code location.
- The concrete failure scenario.
- The expected behaviour.
- Why the implementation fails to meet that expectation.
- A suggested remediation or regression test.

Avoid speculative findings and unrelated architectural expansion.

Do not automatically modify files, resolve review findings, approve pull requests or merge branches on behalf of the developer.