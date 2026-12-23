-- PostCC fork migration (see 9001 for the numbering rule).
--
-- A sign-up trial is a set of temporary allowance grants given when an
-- organization is created: for a number of days the free plan's limits are
-- lifted to those of a paid plan. The grants use their own source so that a
-- person gets one trial: like other grants they follow the person through a
-- deleted organization or account, expired ones included.
ALTER TABLE allowance_grants DROP CONSTRAINT allowance_grants_source_check;
ALTER TABLE allowance_grants ADD CONSTRAINT allowance_grants_source_check
    CHECK (source IN ('task', 'admin', 'trial'));

ALTER TABLE carried_allowance_grants DROP CONSTRAINT carried_allowance_grants_source_check;
ALTER TABLE carried_allowance_grants ADD CONSTRAINT carried_allowance_grants_source_check
    CHECK (source IN ('task', 'admin', 'trial'));

ALTER TABLE departed_allowance_grants DROP CONSTRAINT departed_allowance_grants_source_check;
ALTER TABLE departed_allowance_grants ADD CONSTRAINT departed_allowance_grants_source_check
    CHECK (source IN ('task', 'admin', 'trial'));
