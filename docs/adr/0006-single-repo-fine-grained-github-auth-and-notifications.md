# Single-Repository GitHub Authorization and System Notification Alerts

GoPaste's GitHub Sync is authorized with a user-created fine-grained personal access token (Contents read/write; public repositories allowed). The connect flow takes an explicit `owner/repo` **Sync Repository**, targets that owner when prefilling GitHub's authorization page, and verifies read/write access to that one repository on connect (without restricting how many repositories the token can access), and every transient or important reminder (Apply fallbacks, connection outcomes, expired authorization) is delivered as an OS **System Notification** instead of an in-panel banner. We replaced the previous OAuth App Device Flow (`repo` scope, which grants read/write access to all repositories) because GitHub OAuth Apps cannot scope permissions to a single repository and the broad consent screen deters users; we rejected GitHub Apps because new registrations after 2027-01-05 require expiring user tokens whose refresh needs a `client_secret` that a backend-free desktop app cannot safely hold.

## Considered Options

- **Keep OAuth App Device Flow with `repo` scope**: Rejected because it grants full read/write access to every repository the user can access and cannot be narrowed per repository; only the UI would appear limited.
- **GitHub App with repository installation selection**: Rejected for now because it adds an install step plus short-lived user tokens/refresh rotation requiring a confidential client secret, which conflicts with zero-backend distribution.
- **Fine-grained personal access token (chosen)**: The user creates the authorization from a prefilled GitHub page (`name`, `description`, `contents=write`, `expires_in=none`) and selects a single repository there; GoPaste validates that the authorization reaches exactly one repository and runs the initial sync to confirm write access. It works without any backend or bundled secret.
- **In-panel banners for Apply and connection alerts**: Rejected because the **Main Panel** is transient and loses focus or closes easily; important results must remain visible through the OS notification center.

## Consequences

- The GitHub connection UI shows a single row while disconnected; pressing Connect swaps to a numbered setup screen offering new-repository creation, an `owner/repo` repository field, a prefilled fine-grained authorization page with inline instructions, a masked paste field, an in-button connecting state, and Cancel.
- Connecting verifies the repository address and Contents read/write access, never stores rejected credentials, and does not reject tokens that can also access other repositories; public repositories are allowed and labeled with a `Public` chip beside the clickable repository link, while private ones show `Private`.
- GoPaste no longer creates repositories automatically; sync always uses the persisted `owner/repo` full name of the single **Sync Repository**.
- Authorization expiry/revocation clears the connection, removes the stored authorization, and sends a notification; clicking it opens Settings.
- Apply failures (elevated target, focus-restore failure, generic failure, missing macOS Accessibility permission) are System Notifications only; the macOS Accessibility fallback is guided by a red dot badge on the More button and a Settings → System → Permissions row (macOS only), while the notification permission is requested on first launch and controlled by Settings → System → Notifications with no inline fallback when disabled/denied.
