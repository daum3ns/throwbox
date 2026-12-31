# Changelog

All notable changes to this project are listed here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-31

The first version.

### Added

- Boxes: disposable virtual machines, managed by libvirt, in which Claude Code
  works without permission prompts.
- An interface in the browser with Claude's terminal, and a command line tool
  that can do the same.
- An inbox and an outbox to exchange files with a box.
- Start instructions and a win condition. Claude works until it is met, and goes
  on after a restart.
- Desktop notifications when Claude is done, needs help or reaches the limit.
- Token usage per box, and a daily limit that lets Claude save its work and then
  stops the box.
- A network filter: only port 443 is open at first, and your computer and home
  network are always blocked.
- A setup that checks the requirements, builds the base image and asks for the
  login.
- An entry in the start menu.

[Unreleased]: https://github.com/daum3ns/throwbox/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/daum3ns/throwbox/releases/tag/v0.1.0
