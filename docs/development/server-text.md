# Server text in the reader's language

The server writes some text the apps show as it is: setting names, option
names, help, the reasons a setting is unavailable, and validation messages.
That text is English. The web app translates it when it shows it, from one
catalogue per language.

Text written in the web app itself still goes through Paraglide messages
(`apps/web/messages/`). This page covers only text that arrives from the API.

## How it works

- `apps/web/src/lib/server-text.svelte.ts` exports `serverText(text)` and
  `serverOptionText(option)`. They return the translation for the current
  language, or the text unchanged when there is none.
- `apps/web/src/lib/server-text/<language>.json` is the catalogue of one
  language. A language without a file shows English.

A catalogue has two parts:

```json
{
  "text": {
    "Privacy": "公开范围",
    "Add terms that help people find the video.": "填写能帮观众搜到这个视频的词。"
  },
  "patterns": [["^(.+) is required$", "请填写{1}"]]
}
```

- `text` maps English text, exactly as the server sends it, to its
  translation.
- `patterns` covers messages the server builds from parts. Each entry is a
  regular expression and a translation. `{1}`, `{2}` insert the captured
  groups, and a captured setting name is translated first when the catalogue
  has it: `Category is required` becomes `请填写分类`.

The first matching pattern wins, so keep specific patterns above general ones.
A general pattern such as `^(.+) requires (.+)$` also matches whole sentences
from the server, and would translate half of one. Give those sentences their
own `text` entry; exact text is looked up before patterns.

Option values are stored as identifiers. The app shows `followers_only` as
`Followers only` and looks that form up, so the catalogue key is
`Followers only`.

## Where the app translates

Translate where server data becomes text on screen, and nowhere else. User
content travels in fields with the same names (`title`, `description`), so
never translate a whole response.

| Server text                                                       | Where it is translated                                                                                    |
| ----------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| Setting names                                                     | `settingLabel` in `lib/setting-label.ts`                                                                  |
| Fixed option names                                                | `settingOptionLabel` in `lib/setting-label.ts`                                                            |
| Setting help, unavailable and disabled reasons                    | `destination-settings-dialog.svelte`, `compose/simple-inline-settings.svelte`, `compose/setting-rules.ts` |
| Output format names                                               | the format lists in the composer and Social Set control                                                   |
| Validation messages                                               | `localizedIssues` and `composerIssues` in `compose/validation.ts`                                         |
| Provider notices and their link labels                            | `noticeSegments` in `compose/setting-rules.ts`                                                            |
| Audit event names (raw action identifiers such as `member.added`) | `actionLabel` in `organization-audit-settings.svelte`                                                     |
| Instance configuration names, help and options                    | `instanceSettingCopy` and `instanceSettingOptionLabel` in `lib/instance-setting-copy.ts`                  |

When another screen shows server text, call `serverText` at the point that
builds its label, and add a row here.

Provider notices (`SettingNotice.text`) are declarations a platform requires,
such as "By posting, you agree to TikTok's Music Usage Confirmation." English
shows the platform's wording as written. A translation must say the same
thing and no more, and it must contain the translation of every link label of
the notice: the notice text and each `links[].label` are separate catalogue
entries, and `noticeSegments` keeps the English notice when a translated label
is not found in the translated text, so a required link is never dropped.

## Email (PostCC)

Email leaves the server already written, so the server translates it itself.

- `apps/server/internal/servertext` embeds a copy of each catalogue and
  exports `Translate(language, text)`. The web files stay the ones to edit;
  run `bun scripts/postcc/sync-server-text.mjs` after changing one. A test in
  that package fails while the copies differ, and compiles every pattern with
  Go's regular expressions, which do not have lookarounds or backreferences.
- `internal/userlanguage` keeps the language a person uses the app in
  (`user_languages`, migration 9009). Sign-up reads it from the request, the
  way the web app decides its own language: the `PARAGLIDE_LOCALE` cookie,
  else the first `Accept-Language` entry the app is offered in. After that the
  web app reports it with `PUT /auth/language` (`lib/language-report.ts`) when
  a session starts in a language the server has not been told and when the
  language changes.
- `passwordmail/content.go` writes every email. A notification's title and
  body go through `servertext.Translate`; the sentences only email has
  (subjects, link labels, the invitation, the verification code) are in
  `passwordmail/words.go` and `notifications/email_language.go`, in English
  and Chinese. A language without words reads as English.
- The product is named from `productbrand`. Stored text that still says
  OpenPost is renamed after translation, so catalogue keys match the text as
  the server wrote it.
- An invitation is written in the invited person's language when they have an
  account, else in the inviter's.

A new notification needs its title, body and action label in the catalogue,
then the sync script.

## Pushes to the phone app (PostCC)

A push is written in the language the phone registered, else in the one the
person uses the app in. It does not reuse the notification's title and body:
its texts are in `apps/server/internal/services/notifications/push_text.json`,
in every language the app is offered in, and a test holds that none is missing.
A push names platforms and counts, and never what a post or comment says, a
person or an email address, because it is shown on a locked screen.

A new notification topic needs a `topic.<id>` text in every language there.

Left in English on purpose:

- Option lists that come from the connected account (playlists, boards,
  channels, categories). They can hold names the user chose. The exception is
  TikTok's audience choices, which are fixed values: `providerOptionLabel`
  names them from the app's own messages.

## Finding what is not translated

```sh
bun scripts/server-text.mjs zh
```

lists every setting name, option name, help text, reason and notice in the
capability catalogue and the instance configuration that the language still
shows in English.

Validation messages are built at run time and are not in that list. Their
English templates are the `fmt.Sprintf` and message literals in
`apps/server/internal/capabilities/`:

```sh
grep -hoE 'Sprintf\("[^"]+"' apps/server/internal/capabilities/*.go | sort -u
```

Each template needs one pattern, with `%s` and `%d` replaced by capture
groups.

## The product name

The server's text is shared with upstream and says OpenPost. `serverText`
shows it as PostCC (and "an OpenPost" as "a PostCC") in every language, after
translating. Lower-case identifiers such as `openpost_scheduler` keep the
upstream spelling. Problem details shown through `toUserMessage` go through
`serverText` too, so they are translated and renamed the same way.

## Adding a language

Copy `zh.json` to `<language>.json` and translate the values. Keep the keys
and the regular expressions unchanged. `server-text.test.ts` shows how to
check a catalogue.

Instance configuration copy (`internal/config/managed.go`) goes through
`instanceSettingCopy` and is part of the report. Audit event names are not in
the report; their identifiers are the `Action` values in the Go services.
