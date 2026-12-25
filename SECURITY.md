# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: open the repository's **Security** tab and choose
**Report a vulnerability**. Do not open a public issue, pull request or discussion for a security
problem.

Include the version, the tool, its arguments, the answer you got and the answer you expected. Never attach your settings
with keys in them. You should get a first response within a week. Fixes go into the next release; older releases do not get
backported fixes.

## What counts as a vulnerability

- A tool signs or sends a transaction, or the program asks for a private key.
- A client makes the server contact a node that is not in the settings, or a private network through a disclosure link.
- Text from the chain or a document appears outside a block marked `untrusted`, or changes the description of a tool.
- `prepare_transaction` works while it is turned off, for a project that is not in the settings, or for a Safe that is not
  listed there.
- A prepared call does something other than its explanation says.
- The HTTP transport answers without the token, or to a web page from another site.
- A key, a token or the address of a node appears in an answer or a log.
- A contract, a document or a client makes the program crash or use unbounded time or memory.

The cases listed under Limitations in the README are known. Errors in the reports belong to
[rwa-inspect](https://github.com/DevLab-RWA/rwa-inspect), errors in the events to
[rwa-watch](https://github.com/DevLab-RWA/rwa-watch).
