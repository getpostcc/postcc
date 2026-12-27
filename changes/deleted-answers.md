### Changed

- Deleting a post also empties the answers kept for the requests that made or changed it, which quote its text. Sending such a request again answers `410` with the code `publication_deleted` instead of the old post, and never makes the post a second time.
