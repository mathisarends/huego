# CLI vision

huego should give people, scripts, and agents a small set of commands they can
combine. For stored resources such as scenes, use `list`, `get`, `create`,
`update`, and `delete`. Keep `create` and `update` consistent so an agent can
use the same flags to define a setting and to change it later.

Prefer a flag on an existing command when the underlying operation is the
same. Saving the current lights is `scene create --capture`, copying a scene
is `scene create --from`, and adjusting two lamps takes one `scene update`
with two `--brightness` flags.

Give an operation its own verb when it has a distinct effect. For example,
`scene activate` applies a saved scene to the physical lights. Keeping it
separate lets an agent prepare and inspect a scene before turning it on.

Use local command help for flags, units, and valid combinations. Document
JSON fields, exit codes, and retry behavior with the CLI interface. A
machine-readable command description can be added when an integration
needs to discover commands at runtime. Derive it from Cobra and the
validation rules so the description remains tied to the implemented commands.
