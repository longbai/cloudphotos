# cloudphotos

These principles apply throughout the repository.

- **Keep source libraries read-only.** Never modify originals, albums, or metadata. Preserve missing values and never invent data or simulate edits locally.
- **Protect user data.** Isolate accounts and profiles. Stop on account mismatch. Keep private media, locations, and credentials out of logs, fixtures, and version control.
- **No cross-provider dependencies.** Code in one provider must never depend on another provider's code.
- **Share common behavior.** Implement reusable logic and its tests once. Pass platform differences into shared APIs through parameters or narrow interfaces. Keep user-facing behavior consistent across providers.
- **Stay within scope.** Do not take additional actions without the user's authorization.
- **Verify changes.** Use isolated tests with synthetic data and mock services. Check all affected providers when shared code changes.
- **Language conventions**
  - Write the root `README.md` in Chinese.
  - Use English for all other documentation, code comments, and CLI output, including error messages.
  - Keep non-English literals in code and tests only when required by a platform protocol, web interface, or test case.
