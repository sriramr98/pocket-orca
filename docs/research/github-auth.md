# GitHub Scoped Repository Access on an Orca Host

This document compares three GitHub authentication options for a single user who wants to clone and push selected private repositories from an **Orca Host**. In Hosted Orca, the **Orca Host** stores Git credentials in **Host State**, and an **Orca Client** or the **Lifecycle App** does not keep long-lived Git credentials.

## Summary Comparison

| Feature | Fine-grained PAT | GitHub App (Personal Account) | SSH Deploy Keys |
| :--- | :--- | :--- | :--- |
| Repository scope | Selected repositories under one owner | Selected repositories on the installed account | One key per single repository |
| Write access for push | `Contents` (`Read and write`) | `Contents` (`Read and write`) | **Allow write access** checkbox |
| Pull requests / API | `Pull requests` (`Read and write`) | `Pull requests` (`Read and write`) | Not supported |
| Token / key lifetime | Default 30 days; up to 366 days or **No expiration** (unless policy blocks it) | Installation token: 1 hour; User access token: 8 hours (refresh token: 6 months) | No automatic expiration |
| Setup on **Orca Host** | One token in **Host State** via credential helper or `GH_TOKEN` | App private key + helper script (or Device Flow) in **Host State** | One SSH key pair + `~/.ssh/config` host alias + custom remote URL per repository |
| Mobile-only bootstrap | Create token in mobile browser (supports pre-filled URL) and paste into **Lifecycle App** or **Orca Client** | Complex: register app, download private key, install app, or run Device Flow | Complex: copy each public key from **Orca Host** into each repository settings page |

---

## 1. Fine-Grained Personal Access Tokens (PATs)

### Repository Scoping and Permissions

A fine-grained PAT belongs to one resource owner (your personal account or one organization) and lets you choose **Only select repositories** instead of all repositories ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). A fine-grained PAT cannot span multiple unrelated organizations or contribute to public repositories where you are not a member or outside collaborator ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)).

You grant granular **No access**, **Read-only**, or **Read and write** levels per permission ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens), [Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)):

* **Clone and pull:** Grant `Contents` (`Read-only`) ([Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)).
* **Push commits and branches:** Grant `Contents` (`Read and write`) ([Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)).
* **Create and manage pull requests:** Grant `Pull requests` (`Read and write`) ([Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)).
* **Basic repository metadata:** GitHub requires `Metadata` (`Read-only`) for basic repository lookups ([Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)).

### Expiration Limits

The default expiration for a new fine-grained PAT is 30 days ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). On a personal account, you can choose predefined intervals, a custom date up to 366 days, or **No expiration** ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). If you target an organization or enterprise that enforces a maximum lifetime policy (capped up to 366 days), GitHub blocks tokens that exceed that limit or use **No expiration** ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). When a token expires, GitHub revokes it automatically ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)).

### Git HTTPS Credential Helpers and `gh` CLI

GitHub does not support password authentication for Git over HTTPS; you must use a token, GitHub CLI (`gh`), or Git Credential Manager ([Caching your GitHub credentials in Git](https://docs.github.com/en/get-started/getting-started-with-git/caching-your-github-credentials-in-git), [About remote repositories](https://docs.github.com/en/get-started/getting-started-with-git/about-remote-repositories#cloning-with-https-urls)).

On an **Orca Host**, you have these options to keep the fine-grained PAT in **Host State** without embedding the secret in `.git/config`:

* **`GH_TOKEN` with `gh auth setup-git`:** GitHub CLI documentation states that `gh auth login --with-token` targets classic PATs and can cause unexpected behavior with fine-grained PATs because of strict resource scoping ([Authenticating with GitHub CLI](https://docs.github.com/en/github-cli/github-cli/authenticating-with-github-cli)). Instead, GitHub recommends setting the `GH_TOKEN` environment variable for fine-grained PATs ([Authenticating with GitHub CLI](https://docs.github.com/en/github-cli/github-cli/authenticating-with-github-cli)). Running `gh auth setup-git` configures `gh` as the Git credential helper so standard `git` commands read credentials from `GH_TOKEN` ([Authenticating with GitHub CLI](https://docs.github.com/en/github-cli/github-cli/authenticating-with-github-cli)).
* **Interactive `gh auth login` (caveat):** Interactive `gh auth login` uses a browser OAuth/device flow and stores an OAuth token rather than a repository-scoped fine-grained PAT ([Authenticating with GitHub CLI](https://docs.github.com/en/github-cli/github-cli/authenticating-with-github-cli)). OAuth apps access every repository the user can reach instead of selected repositories ([Differences between GitHub Apps and OAuth apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/differences-between-github-apps-and-oauth-apps)).
* **Git Credential Manager (GCM):** GitHub recommends GCM for automatic token management and OS keyring storage ([Caching your GitHub credentials in Git](https://docs.github.com/en/get-started/getting-started-with-git/caching-your-github-credentials-in-git)). On a headless Linux **Orca Host**, GCM requires a configured secret store or browser/device flow, and its default OAuth flow also uses broad app scopes rather than a fine-grained PAT.
* **Built-in Git `store` or `cache` helpers:** Git supports `git config --global credential.helper store` (which saves credentials in plain text in `~/.git-credentials`) and `git config --global credential.helper cache` (which holds credentials in memory only) ([Caching your GitHub credentials in Git](https://docs.github.com/en/get-started/getting-started-with-git/caching-your-github-credentials-in-git)). When you pass a fine-grained PAT directly to Git over HTTPS (or store it via a credential helper), you can supply the token as the password or use `oauth2:TOKEN` ([About remote repositories](https://docs.github.com/en/get-started/getting-started-with-git/about-remote-repositories#cloning-with-https-urls)). Note that plain-text `~/.git-credentials` inside **Host State** lets any process running as the Host user read the token.

### Mobile-Only Bootstrap

A user can create a fine-grained PAT on a mobile browser by opening GitHub **Settings** -> **Developer settings** -> **Personal access tokens** -> **Fine-grained tokens** -> **Generate new token** ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#creating-a-fine-grained-personal-access-token)).

GitHub also supports pre-filling the fine-grained PAT form with URL query parameters on `https://github.com/settings/personal-access-tokens/new` ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). For example, the **Lifecycle App** or **Lifecycle Controller** can open a pre-filled link with `name`, `description`, `target_name`, `expires_in` (`1` to `366`, or `none`), and permission parameters such as `contents=write` and `pull_requests=write` ([Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). The user selects the target repositories on mobile, taps **Generate token**, copies the token once, and sends it to the **Orca Host** during setup.

---

## 2. GitHub Apps (Personal Account Installation)

### Repository Scoping

You can register a GitHub App under your personal account and install it on that personal account ([Registering a GitHub App](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app), [Installing your own GitHub App](https://docs.github.com/en/apps/creating-github-apps/setting-up-a-github-app/installing-your-own-github-app)). During installation, you choose **All repositories** or **Only select repositories** ([Installing your own GitHub App](https://docs.github.com/en/apps/creating-github-apps/setting-up-a-github-app/installing-your-own-github-app)). If the app creates a new repository, GitHub grants the app access to that new repository automatically ([Installing your own GitHub App](https://docs.github.com/en/apps/creating-github-apps/setting-up-a-github-app/installing-your-own-github-app)). Unlike OAuth apps (which use broad scopes like `repo` across all user repositories), GitHub Apps use fine-grained repository permissions such as `Contents` and `Pull requests` ([Differences between GitHub Apps and OAuth apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/differences-between-github-apps-and-oauth-apps)).

### Installation Access Tokens vs. User-to-Server Tokens

A GitHub App supports two token models for repository access ([About authentication with a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/about-authentication-with-a-github-app)):

1. **Installation access tokens (server-to-server):**
   * **How it works:** The **Orca Host** keeps the GitHub App private key (`.pem`) in **Host State**, signs a short-lived JSON Web Token (JWT), and calls `POST /app/installations/{installation_id}/access_tokens` to get an installation access token ([Generating a JSON Web Token (JWT) for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-json-web-token-jwt-for-a-github-app), [Generating an installation access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app)).
   * **Expiration:** Each installation access token expires after 1 hour ([Authenticating as a GitHub App installation](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation)).
   * **Per-token narrowing:** The token request can pass `repositories` or `repository_ids` to narrow access to a subset of the installation's repositories ([Authenticating as a GitHub App installation](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation)).
   * **Git usage:** Git clones and pushes over HTTPS using `x-access-token` as the username and the installation access token as the password (`https://x-access-token:TOKEN@github.com/owner/repo.git`) ([Authenticating as a GitHub App installation](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation)). Because the token expires after 1 hour, the **Orca Host** needs a custom Git credential helper script that exchanges the App private key for a fresh token on demand.
   * **Identity:** Actions occur under the app's bot identity (`@app-name[bot]`), not your personal user identity ([Differences between GitHub Apps and OAuth apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/differences-between-github-apps-and-oauth-apps)).

2. **User access tokens (user-to-server):**
   * **How it works:** The user authorizes the GitHub App through either the Web Application Flow (`GET /login/oauth/authorize`) or the headless Device Flow (`POST /login/device/code`) ([Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)).
   * **Scope:** Access uses the intersection of what the user can access and what the GitHub App installation permits ([Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)).
   * **Expiration:** By default, expiring user access tokens expire after 8 hours, and GitHub returns a refresh token valid for 6 months ([Token expiration and revocation](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/token-expiration-and-revocation)). Using the refresh token issues a new user access token plus a new refresh token, and invalidates the old tokens ([Token expiration and revocation](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/token-expiration-and-revocation)).
   * **Identity:** Actions occur on behalf of the user rather than the bot ([About authentication with a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/about-authentication-with-a-github-app)).

### Trade-Offs for Single-User Orca Host

GitHub recommends GitHub Apps over PATs for multi-user or organization automation because installation tokens expire after 1 hour and do not depend on one employee's account ([Choosing between GitHub Apps and personal access tokens](https://docs.github.com/en/apps/creating-github-apps/deciding-when-to-build-a-github-app/choosing-between-github-apps-and-personal-access-tokens)). However, for a single-user self-hosted **Orca Host**, a GitHub App adds high setup work: the user must register an app, create and copy a `.pem` private key (or client ID and client secret) onto the **Orca Host**, install the app, and run a custom helper to refresh 1-hour installation tokens or 8-hour user tokens. In addition, the `.pem` private key in **Host State** can create fresh 1-hour tokens until you revoke the key, so its **Orca Host** security boundary is similar to keeping a fine-grained PAT in **Host State**.

---

## 3. Per-Repository SSH Deploy Keys

### How Deploy Keys Work

A deploy key is an SSH key pair that connects directly to one GitHub repository rather than a user account ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)). Deploy keys are read-only by default; to push commits or tags from the **Orca Host**, you must select **Allow write access** when you add the public key under repository **Settings** -> **Deploy keys** ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)).

### Multi-Repository Friction vs. One Fine-Grained PAT

GitHub enforces a strict uniqueness rule for deploy keys: you cannot reuse one SSH key as a deploy key on more than one repository ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)). When an **Orca Host** accesses multiple repositories with deploy keys, you must:

1. Create a separate SSH key pair on the **Orca Host** for each repository ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)).
2. Upload each public key individually to each repository's **Deploy keys** page and enable **Allow write access** on each ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)).
3. Add a separate `Host` alias for every repository in `~/.ssh/config` pointing to `HostName github.com`, `IdentityFile`, and `IdentitiesOnly yes`, because standard `github.com` SSH connections otherwise pick only one default key ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)).
4. Rewrite every repository's Git remote URL to use its custom host alias (for example, `git@github.com-repo-1:OWNER/repo-1.git`) ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys)).

Compared with one fine-grained PAT covering selected repositories:

* **Per-repository isolation:** A compromised deploy key exposes only one repository, whereas a compromised fine-grained PAT exposes all selected repositories attached to that token ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys), [Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)).
* **No API or PR support:** Deploy keys authorize Git over SSH only; they cannot call GitHub REST or GraphQL APIs or run `gh pr create`. A fine-grained PAT with `Pull requests` (`Read and write`) supports both Git operations and PR workflows ([Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)).
* **No automatic expiration:** Deploy keys stay active indefinitely until you delete them, while fine-grained PATs support bounded expiration dates ([Managing deploy keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys), [Managing your personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)).
* **Poor mobile-only bootstrap:** Adding a new repository with deploy keys requires copying a new public key out of the **Orca Host** and pasting it into that repository's GitHub settings, plus updating `~/.ssh/config` and remote URLs. With one fine-grained PAT, the user can adjust selected repositories in GitHub's web UI or create one token on mobile and update **Host State** once.
