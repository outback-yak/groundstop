# Security

Groundstop is a security tool, so a way around it matters more than an ordinary bug. What it
defends against, and what it does not, is in [docs/THREAT-MODEL.md](docs/THREAT-MODEL.md):
section 5 lists what must always hold, section 6 the status of each known threat, and section 7
what is out of scope.

## Reporting a way through

Please report it in private, not in a public issue.

Use GitHub's private reporting on this repository: the **Security** tab, then **Report a
vulnerability**. Only the maintainers see the report.

Say what you ran (the version from `groundstop version`, the driver, the network mode), what a
guest or a file did, and what it reached that it should not have. A probe that can be run again
is worth more than a description.

A report is acknowledged within three working days. It is published with its fix, or after 90
days, whichever comes first, and with your name if you want it there.

## What counts

Anything that breaks an invariant of section 5 of the threat model, for example:

- a guest that reaches the host, the local network, or a site its network mode does not allow;
- a file written on the host outside an apply, outside the project folder, or inside `.git`;
- a held file written without being released;
- guest text that runs, becomes markup in the web app, or ends up in a path or a command;
- a page of another origin, or another user of the computer, using the daemon or the web app;
- a sandbox file or a recipe that widens access without being accepted.

The threats the threat model already lists as open are known; a new way to use one is still
welcome.

## What does not

The things section 7 of the threat model says Groundstop does not defend against: a hostile user
of the host itself, data the user chose to send out, the content of a change the user reviewed and
applied, and prompt injection as such.

## Versions

There are release candidates and no final release yet. Fixes go to the main branch and into the
next candidate; older candidates get none.
