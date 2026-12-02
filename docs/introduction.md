---
title: Introduction
weight: 1
---

This package will monitor your Laravel Go schedule. It writes an entry to a log table in the database each time a scheduled task starts, finishes, fails or is skipped. Using the `list` command you can check when the scheduled tasks have been executed.

This package can also sync your schedule with [Oh Dear](https://ohdear.app). Oh Dear will send you a notification whenever a scheduled task doesn't run on time or fails.

Start with [installation and setup](installation-and-setup.md), then read [usage](usage.md).

The PHP package documents these topics in its README and keeps screenshots in `docs/`. These pages follow the README's installation and usage sections, adapted to Laravel Go. The Rust port supplied additional lessons about failure events, durable delivery and completion deadlines. See [monitoring](monitoring.md) for those contracts and the framework differences.
