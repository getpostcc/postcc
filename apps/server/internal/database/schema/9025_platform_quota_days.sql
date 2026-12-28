-- What the whole instance used of a platform's daily quota. A day is the
-- platform's own: YouTube starts a new one at midnight Pacific time.
CREATE TABLE platform_quota_days (
    platform text NOT NULL,
    day date NOT NULL,
    used bigint NOT NULL CHECK (used >= 0),
    PRIMARY KEY (platform, day)
);
