# Changelog

All notable changes to Restic Backup are documented here.

## 0.2.27 - 2026-11-30

### Added

- Lazy snapshot browser with directory navigation and path search.
- Selective restore from a selected file or directory.
- Browser download for individual files in a snapshot.
- Restore target prefilled from the original source path.
- Create-folder action in the built-in path picker.
- Repository health summary, overdue backup detection, and friendly guidance.
- Webhook notifications for important job and health events.
- Maintenance actions for repository checks, old-snapshot cleanup, and prune.
- Repository annotation file named `本目录说明.txt`.

### Changed

- Separated reusable backup tasks from generated snapshots.
- Deleting a backup task keeps historical snapshots.
- Deleting a repository removes only its saved app configuration.
- Repository location and backend type are read-only after creation.
- Snapshot deletion updates the UI immediately while removal continues in the
  background.
- MPK and FPK packages run as root so local file selection and restore are not
  blocked by fnOS application-user group boundaries.

### Security

- Packaged web/API traffic uses a package-scoped Unix Domain Socket.
- Saved repository and SSH passwords use owner-only file permissions, but are
  not encrypted at rest beyond the host and package data-directory controls.

## Earlier versions

Versions before 0.2.27 were developed as private MDesk and fnOS test builds.
Their detailed acceptance logs are intentionally not part of the public source
repository.
