# Carl knowledge access

The user wants Carl to use the knowledge and files available under their account. Carl already runs with the user's normal file permissions and has `read_file`, `list_files`, and bounded `grep` tools. It does not have a persistent, comprehensive knowledge index, and the model does not automatically receive all files at startup.

## First increment

At startup, point Carl to the private ChatGPT handoff archive's `README.md` and `20-context/handoff-notes.md`, and require it to read them when relevant. Keep archive text out of the repository, commits, prompt files, logs, and generated reports. Respect `sharing-policy.yaml`; do not pass refused files to workers. The startup pointer must degrade cleanly on other users' machines where this archive does not exist.

## Later increment

Add an explicit source registry and on-demand search across user-selected local directories. Keep source paths and policy under private user configuration. Exclude credentials, browser profiles, keys, caches, and other secret locations by default. Return source paths and excerpts only when needed for a task; do not create a bulk copy of all personal files or expose private content to spawned workers by default. Record which source supported each answer without logging its text in performance events.

The source registry should be inspectable by CLI and support reversible add/remove operations. A webcam presence signal can be explored as a separate user-authentication input; it cannot replace the native password prompt for administrative actions.
