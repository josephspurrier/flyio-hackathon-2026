# Knowledgebase

Everything about how Sprite Agent is built and why, kept next to the code.

| Folder | What goes there |
|---|---|
| [setup/](setup/) | How to run, deploy, configure and test it. [configuration](setup/configuration.md) is the one place every setting is listed. |
| [decisions/](decisions/README.md) | One ADR per decision, and the list of completed features. |
| [backlog/](backlog/backlog.md) | Follow-on work by feature, each with its first step. |

## When a feature ships

1. Write or update its ADR in `decisions/`, with what was measured.
2. Add it to the completed table in `decisions/README.md`.
3. Remove it from the backlog, and add any follow-ups it revealed.
4. New settings go in `setup/configuration.md`, new steps in
   `setup/deploy.md` or `setup/testing.md`.
