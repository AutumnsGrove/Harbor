# The iOS Shortcut

The share sheet's way into Harbor. It posts to the Worker, so it works with the VPN off and with the potato
asleep; the save waits in the queue and the potato picks it up.

## Before you start

You need the Worker's address and a `shortcut` token.

- The address is the Worker's public URL, for example `https://harbor.example.workers.dev`.
- The token comes from **Settings → Sources and tokens → iOS Shortcut → Rotate** (or *Create a token*). It is
  shown once. Copy it into the Shortcut in the same sitting.

The token sits in plaintext inside the Shortcut on your phone. That is accepted: it can only add saves, and
revoking it is one tap in Settings. Do not paste it anywhere else.

## The Shortcut

Create a new Shortcut named **Save to Harbor**. In its details, turn on **Show in Share Sheet** and accept
**URLs** and **Text**. Then add these actions in order.

1. **Receive** *URLs and Text* from *Share Sheet* (this is added for you).
2. **Get Contents of URL**
   - URL: `https://harbor.example.workers.dev/save`
   - Method: **POST**
   - Headers:
     - `Authorization` = `Bearer ` followed by your token
     - `Content-Type` = `application/json`
   - Request Body: **JSON**, with these fields.
     - `link` (Text): the *Shortcut Input* variable
     - `title` (Text): the *Name* of the Shortcut Input (optional; leave it out if the input has none)

   The body the Worker receives is exactly:

   ```json
   { "link": "https://example.com/an-article", "title": "An article" }
   ```

   To save text instead of a page, send `{ "note": "the text" }`. A body needs a `link` or a `note`; `link` must
   start with `http://` or `https://`.
3. **Get Dictionary from Input** (input: *Contents of URL*).
4. **Get Dictionary Value** for the key `status`.
5. **If** *Dictionary Value* **is** `queued`
   - **Show Notification**: `Saved to Harbor`
6. **Otherwise**
   - **Get Dictionary Value** for the key `error` (from the dictionary in step 3).
   - **Show Alert**: `Harbor did not save this: ` followed by that value.
7. **End If**

The Worker answers `{"status":"queued","id":"…"}` when it has the save, and `{"error":"…"}` otherwise, so
step 5 is the difference between a Shortcut that says it worked and one that did. If the phone cannot reach the
Worker at all, Shortcuts shows its own error; that is also visible.

## Test it

Run it once from the Shortcuts app, not the share sheet, with a note. Add a **Text** action reading `shortcut
test` above step 2 and use `{ "note": … }` for the body, or share a link from Safari. You should see **Saved to
Harbor**, and the item appears in Harbor with source *iOS Shortcut* within a minute.

Then prove the failure path before you rely on it: change one character of the token and run it again. You must
see the alert `Harbor did not save this: unauthorized`. If you see a success notification, the Shortcut is
wrong, not the token: check that step 5 compares the `status` value, not the response as a whole.

| What you see | What it means |
|---|---|
| `Saved to Harbor` | The Worker queued it. |
| `… unauthorized` | The token is wrong or revoked. Create a new one in Settings and paste it in. |
| `… slow down` | More than 30 saves a minute from one network. Wait a minute. |
| `… invalid` or `body too large` | The link is not http(s), or the body is over 96 KB. |
| Shortcuts' own error | The phone could not reach the Worker. |

## Rotating the token

Rotate in Settings, open the Shortcut, and replace the token in the `Authorization` header. The old token stops
working the moment you rotate, so the old Shortcut fails with `unauthorized` and the new one works. Telegram is
unaffected; each door has its own token.
