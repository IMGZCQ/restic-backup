# Restic Backup for fnOS

Restic Backup 0.2.27 packages restic 0.19.1 behind a Vue 3 interface. The Go
bridge serves the UI and API through a package-scoped Unix Domain Socket. It
does not listen on a TCP port.

Repositories contain the actual restic data. Backup tasks are reusable
configurations that create snapshots when run manually or by their interval,
daily, or weekly schedule. Creating or editing a task does not create a
snapshot. Snapshots can be restored or deleted individually. Deleting a task
keeps its historical snapshots.

The package runs as root. Path buttons use the built-in filesystem browser, so
the selectable source and restore paths are limited by the host filesystem and
mount permissions visible to root. Repository passwords and optional SSH login
passwords are stored in the package data directory; the files are created with
owner-only permissions but are not encrypted at rest.

## Runtime layout

- Socket: `${TRIM_APPDEST}/app.sock`
- PID: `${TRIM_PKGVAR}/app.pid`
- Log: `${TRIM_PKGVAR}/app.log`
- Data: `${TRIM_DATA_SHARE_PATHS%%:*}/data`
- Fallback data: `${TRIM_PKGVAR}/data`
- Managed SSH known hosts: `<data>/ssh/known_hosts`

The uninstall wizard can preserve application data or delete only app-private
configuration, tasks, saved credentials, and cache. It never deletes restic
repositories, snapshots, user files, or authorized paths. Repository location
and backend type are read-only while editing an existing repository.

## Included software

- restic 0.19.1, BSD 2-Clause
- Vue 3.5.13, MIT
- Lucide 0.468.0, ISC

See `THIRD_PARTY_NOTICES.md` and `licenses/` for details.
