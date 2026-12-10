# Hosted Orca

Hosted Orca lets one person use laptop and mobile devices as interchangeable clients to a personal coding environment whose execution continues independently of any connected device. Each self-hosted installation is single-user and provider-independent.

## Language

**Orca Host**:
The single user's persistent Orca execution host, spanning its Orca runtime, projects and **Orca Workspaces**, configuration and history, and agent and development processes.
_Avoid_: Host-wide Workspace, Cloud Workspace, VM, MicroVM, Backend

**Orca Workspace**:
A project-scoped Orca working unit backed by a Git worktree or folder, with its own agent terminals, editor and browser tabs, diffs, and panes.
_Avoid_: Orca Host, Environment

**Orca Client**:
An official Orca desktop, browser, or mobile interface used to work with an **Orca Host**, without owning its execution or holding long-lived infrastructure, Git, or agent-provider credentials.
_Avoid_: Client, thin client, execution node

**Lifecycle Controller**:
The authenticated control interface for creating, waking, stopping, and reporting the status of an **Orca Host**.
_Avoid_: Backend, wake-up app

**Host Provider**:
An adapter boundary between an **Installation** and a hosting platform, representing the platform's compute and storage as an **Orca Host**.
_Avoid_: Backend, Workspace Provider

**Lifecycle App**:
The mobile interface to the **Lifecycle Controller**, used to authenticate, inspect status, create, wake, stop, or replace an **Orca Host**, and hand off to Orca Mobile for actual coding work.
_Avoid_: Orca Client, Orca Mobile, wake-up app

**Controller Pairing**:
One-time enrollment of a **Lifecycle App** with a **Lifecycle Controller**, producing a revocable device session.
_Avoid_: Pairing, Orca Pairing

**Orca Pairing**:
One-time enrollment of an **Orca Client** with an **Orca Host** through Orca's short-lived pairing offer, whose Host-side authorization is retained as **Host State**.
_Avoid_: Pairing, Controller Pairing

**Stop**:
An explicit shutdown of an **Orca Host** that ends running processes while retaining **Host State** for a later wake.
_Avoid_: Pause, suspend, hibernate

**Wake**:
An explicit operation that makes an existing stopped **Orca Host** available again without creating a replacement or guaranteeing that former processes resume.
_Avoid_: Resume, create

**Host Replacement**:
Explicit substitution of an existing **Orca Host** after a recovery snapshot, never an automatic response to an unhealthy Host.
_Avoid_: Auto-recovery, automatic recreation

**Host State**:
The projects, **Orca Workspaces**, Orca configuration and history, host identity, paired-device authorization, agent-provider state, and uncommitted work that remain part of an **Orca Host** across shutdown and infrastructure replacement.
_Avoid_: Workspace State, root disk, local state

**Installation**:
An independent single-user deployment of Hosted Orca containing one **Orca Host**, its **Lifecycle Controller**, and one selected **Host Provider**.
_Avoid_: Account, tenant

**Host Manifest**:
A versioned `host.yaml` declaration of an **Installation**'s **Toolchain**, **Configuration**, and **Credentials**.
_Avoid_: recipe, provisioning file

**Host Provisioning**:
The one-time process that builds the **Orca Host** container image from a **Host Manifest**'s **Toolchain** and applies its **Configuration** and **Credentials** to **Host State**.
_Avoid_: bootstrap, one-time setup

**Toolchain**:
The languages, SDKs, and agent-harness CLIs baked into the **Orca Host** container image, version-pinned so an **Installation** is reproducible.
_Avoid_: dependencies, packages

**Configuration**:
Non-secret per-user settings (such as Git identity and dotfiles) stored in **Host State**.
_Avoid_: settings, preferences

**Credentials**:
Secret material (personal access tokens, API keys, and harness logins) the **Orca Host** uses on the user's behalf, stored in **Host State**.
_Avoid_: secrets, tokens

**Host CLI**:
The standalone command-line tool (`orca-host`) that creates, configures, pairs, and manages **Installations** from a user's machine.
_Avoid_: setup script, setup tool
