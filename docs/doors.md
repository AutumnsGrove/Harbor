# Front doors

Four ways in, all attributed. Two are public and go through the Worker (Telegram and the iOS Shortcut); two are
tailnet-only and post straight to the potato (the quick-save page and the Android share target). The in-app
composer is the fifth way and needs no setup. The design is in [design.md §5](design.md#5-save-path); this file
is the setup.

| Door | Reaches | Needs the VPN | Token | Saved as |
|---|---|---|---|---|
| Telegram bot | the Worker | no | yes (the webhook secret) | `telegram` |
| iOS Shortcut | the Worker | no | yes | `shortcut` |
| Quick-save page (`/quick`) | the potato | yes | none | `quick` |
| Android share target | the potato | yes | none | `share` |

A door token can append a save and nothing else. A leaked one adds junk; it cannot read or delete anything.
Rotate or revoke either from **Settings → Sources and tokens**. The Worker stores only a hash, so a new token is
shown once, in the dialog, and is gone when it closes.

## Telegram

A dedicated bot with its own token, never one shared with another project. Only the owner is served: anyone else
who messages it gets a bare 200 from the Worker, no reply and no row, so a stranger cannot tell the bot exists.

1. **Create the bot.** Message BotFather, send `/newbot`, pick a name and a username. It answers with the bot
   token. Treat that as a secret: use the `add-secret` workflow or `wrangler secret put`, never a chat, a file or
   a command line.
2. **Find your Telegram user id.** Send your new bot any message, then read it back before a webhook exists
   (`getUpdates` refuses to work once one is set). Feed the URL on stdin so the token never sits in `ps`:

   ```bash
   read -rs TG            # paste the bot token, press return; nothing is echoed
   printf 'url = "https://api.telegram.org/bot%s/getUpdates"\n' "$TG" | curl -s -K - | jq '.result[].message.from.id'
   unset TG
   ```

3. **Give the Worker both values:**

   ```bash
   cd worker
   wrangler secret put TELEGRAM_BOT_TOKEN   # the bot token, used for the one-word "saved" reply
   wrangler secret put TELEGRAM_OWNER_ID    # the number from step 2
   ```

   With no owner id set the bot answers nobody, which is the safe state.
4. **Point Telegram at the Worker.** Open **Settings → Sources and tokens**, choose Telegram and create (or
   rotate) its token. Harbor mints the secret and calls `setWebhook` with it for you, so there is nothing to copy.
   If the dialog says Telegram could not be told, rotate again once the Worker has `TELEGRAM_BOT_TOKEN`.
5. **Check it.** Send the bot a link and a line of text. Each becomes an item with source Telegram, and the bot
   answers `saved`. Message it from a second account: no reply, nothing saved.

What it takes: links, text (a note, or a link with the text as its note), photos, documents and albums. A caption
becomes the note. Files over Telegram's 20 MB bot limit and file types outside the allowlist get a reply saying
so and are not saved. Photos, documents and albums are stored by the Worker today; the potato starts pulling them
with phase 6.

## iOS Shortcut

[shortcut.md](shortcut.md) is the step-by-step recipe, including a notification that fails loudly when the token
is wrong.

## Quick-save page

Open `https://<the potato's tailnet name>/quick`, add it to the Home Screen, and save from it: one field, Enter
saves. It carries no token because the tailnet is the gate. With the VPN off it shows an error and keeps what you
typed. That visible failure is the feature, so do not add a token to make it work off the tailnet.

## Android share target

Install Harbor from the browser menu (Chrome: *Install app*). It then appears in the Android share sheet; sharing
a page posts it to Harbor with source `share`. It needs the VPN, like the page itself. iOS has no web share
target, which is what the Shortcut is for. There is a shell-caching service worker (design.md §9) but no
offline copy of anything the box holds: the shell paints from cache, every save and read still needs the VPN.
