---
title: Customers, resellers and packages
short: Customers
description: Give everybody an account with limits of its own. Packages, resellers with their own name and logo, and teams.
---
## Who is who

| | Can |
|---|---|
| Administrator | everything, on all servers |
| Reseller | open accounts for customers of their own, out of what their package gives |
| Customer | look after their own websites, mail and databases |

Customers do not see each other. Each one is a separate user of the system, and every website runs closed off by itself.

## Packages

A package says how much an account may use: websites, disk space, memory, processor, disk speed, traffic. Open **Packages** and press **New package**. A change applies to everybody who has it.

You can also take parts of the panel out, such as mail or the terminal. They are then gone from the menu.

Does one customer need more than the others? Give it to that account alone. The package stays as it is.

## Open an account

Open **Accounts** and press **New account**. Choose the kind and the package. The person gets a letter with a link and chooses the password. For that the panel has to be able to send e-mail: see **Settings**.

```
gockpit accounts add anna@example.com --plan Starter --invite
```

**Open as this person** shows you the panel as they see it. Every step is written down under your name.

## Resellers with their own name

A reseller can have an address of their own for the panel, with their name, logo and colour. Only they and their customers sign in there. Open **Sign-in** for that.

## A team

Under **Team** you let other people work in your account, without giving your password away. Choose what they see: everything, only websites and files, only mail, or only looking. **Activity** shows who did what.

## When somebody does not pay

**Pause** switches the account and its websites off. Nothing is deleted. Switch it on again, and everything is as before.
