### Fixed

- Changing only the shared text of a post through the API, the command line or an AI assistant now changes what every account sends. Before, the accounts kept the old text although the change was reported as saved.
- Accounts with their own version keep it, and what is published stays as it went out. The answer names these accounts with the reason and what they did not take.
- Replacing the parts of a post no longer needs their IDs, unless the edit adds or takes out parts, rewords others and could give a part the pictures, settings or own text of its neighbour; the answer then asks for the IDs. A part keeps the pictures, title, description, link and settings the change leaves out.
- Changing one account's version of a planned post no longer makes the whole post fail when its time comes.
- The record of a published post keeps its text when a part of the thread is removed later.
- `openpost post update --media ""` removes the pictures from the accounts too.
- Text an account kept of a part that was taken out stays in its place in the thread, on the publish page too, and no longer moves to the end or counts as the first comment, also when parts are added later. The answer to every change names the accounts that have such text, and says so when a poll or a link card went with the part. Neither this text nor a first comment takes the poll or the link card of the part beside it.
- A new title also reaches accounts of a post that was made from only a text and a title.
- `openpost post update --content` leaves the title alone unless you give `--title`. The server keeps the title for older versions of the command line too.
