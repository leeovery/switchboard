# Product

Switchboard is a local router for Claude Code. It spreads sessions across several Claude subscriptions, records every request, and shows where the usage stands: in a terminal dashboard, in commands that print JSON for agents, and through a skill that tells Claude about it. It runs on macOS only, and is released and in use.

Its design until now is in `docs/design.md`, one file whose sections are named below, and what a user sees is in the other docs, indexed in `docs/README.md`. `CLAUDE.md` maps the packages.

## Routing

How a request gets its account: `docs/design.md` (Cache and thinking facts the design rests on, Choosing an account, Pinning, Requests that need special handling, Reserves, Forecasting run-outs, Priming), `docs/how-it-works.md`, `docs/limits-and-routing.md`, `docs/pinning-and-moving.md`, `docs/staggered-resets.md` and `docs/reference/routing.md`.

## Accounts and pools

The accounts, their identity, tokens and plans, the primary, and pools: `docs/design.md` (The primary account, Pools, Account identity, Accounts and tokens), `docs/pools.md`, `docs/room-for-the-claude-app.md` and `docs/configuration.md`.

## Setup and running

Installing, launching, the router looking after itself, and what switchboard adds to Claude Code: `docs/design.md` (Setup, Health, The router looking after itself, The skill, The session hook, Uninstall, What doesn't go through the router), `docs/upgrades-and-restarts.md` and `docs/claude-and-switchboard.md`.

## The record of use

The request ledger, the readings, prices and worth, and taking them to another Mac: `docs/design.md` (The request ledger, Export and import, Logging), `docs/your-record.md`, `docs/several-macs.md` and `docs/reference/ledger.md`. This is switchboard's own record of requests, and nothing to do with this design record.

## Dashboard

What each tab shows and how it's drawn: `docs/design.md` (Dashboard), `docs/dashboard.md` and `docs/dashboard/`. The signed-off frames are in `testdata/vhs/reference/`.

## Commands

What each command does and prints, for a person and for an agent: `docs/design.md` (Commands), `docs/commands.md`, `docs/commands/` and `docs/reference.md`.

## Notifications

`docs/design.md` (Notifications) and `docs/notifications.md`.

## Releases

Built, signed and shipped from the owner's Mac: `docs/design.md` (Signing), `.press.toml`, `.mint.toml` and `CLAUDE.md`.

## Plan

What was built when, what's still to check, and the backlog: `docs/design.md` (Milestones, Observed, Checks owed, Backlog) and `CHANGELOG.md`.
