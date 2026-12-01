# Carl dependency installation

Carl runs on the host as `quartermeat`. The owner authorized Carl to install dependencies needed for its tasks, including system-wide packages. Carl should inspect the project's dependency manifest and existing tools, install only what is missing, then verify the installed dependency and the affected task.

Interactive Carl can install a package requiring root through `request_admin_command`. Supply one exact command without a `sudo` prefix; the handoff supplies sudo, shows the command in the terminal, asks for approval each time, and prompts for the password through sudo. The password and privileged command output are not sent to the model. `--yes --write` does not bypass this confirmation.

`run_command` is for user-level commands. A direct `sudo` prefix is refused with a hint to use the administrative handoff, avoiding an unattended password prompt and timeout. Bridge jobs and prompt-file sessions cannot use the handoff; they must report the missing privileged dependency. A Python virtual environment remains an option for project-specific packages but does not restrict Carl's host access.

The existing interactive Carl process keeps its loaded system prompt until it is relaunched. The new dependency guidance applies to newly launched sessions after installing the updated binary.
