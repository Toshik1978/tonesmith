# Security policy

## Reporting a vulnerability

Report a vulnerability with a private vulnerability report on GitHub: open the "Security" tab of this repository (it may
be called "Security and quality") and choose "Report a vulnerability". The report is not public.

Please do not open a public issue, a discussion or a pull request for it: it would tell everybody before there is a fix.

Say in the report

- which version you use (`tonesmith version` prints it);
- what an attacker can do, and what they need for it: an account, a link, a place in the network;
- the steps to see it, as few as possible;
- settings that matter for it, without your own secrets, keys, links or data.

This is a personal project, maintained in free time: reports are welcome, but there is no guaranteed time for an answer
or a fix.

## Supported versions

Only the latest release gets security fixes. Please check that the vulnerability is still there in it.

## What the service protects

[docs/SECURITY.md](docs/SECURITY.md) describes the trust model, the protections and what is not covered. If the service
does not do what it says there, that is worth a report.
