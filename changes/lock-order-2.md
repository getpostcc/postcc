### Fixed

- Two more background tasks take their locks in the same order as everything else: the check that finds an account which has to be connected again, and the reminders about a month that runs out or a week without posts. Before, one of them and somebody changing the same workspace could wait for each other until the database gave one of them up.
- What Google or Apple said about somebody who did not finish signing in is deleted within the hour. Before, it stayed until the next person signed in.
- An email address the sign-in provider has not verified no longer replaces the one shown for a linked sign-in.
