---
title: Work with an AI assistant
short: AI assistants
description: Connect Claude Code, Codex, Cursor or another program that speaks MCP. It may only look, or change things too.
---
Tell the AI you already use what you want, and it does it in the panel: read a log, find out why a site is slow, make a website.

## Connect it

1. The panel needs a name of its own, under **Settings**. Most programs refuse without a real certificate.
2. Open **AI assistant**, choose your program and press **Connect**.
3. Choose what it may do: **Only look**, or **Look and change**.
4. Copy what the panel shows into your program.

It gets an app password of its own. Yours stays with you.

## What it can see

It sees what you see, and no more. A customer's AI sees only that customer's things. Administrators should think twice before they let one change things: theirs reaches the whole server.

What it reads goes to the company behind the AI. That holds for files with passwords in them, too.

**Activity** shows its name beside every change. Remove it in the list, and it is out at once.

## Without a certificate

Over SSH as root, for programs that start a command:

```
ssh root@panel.example.com gockpit mcp --look
```

With `--look` it may only look.

## For your own programs

The same things work without an AI. Send a name and its fields as JSON to `/api`, with the app password. `GET /api` describes all of them as OpenAPI.
