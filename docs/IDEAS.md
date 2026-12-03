# Ideas

Backlog of feature ideas (not yet scheduled unless marked otherwise).

## 1. Web push notifications (PWA) – partly done (2026-10-31)
Done: Web Push infrastructure (VAPID keys in the DB, service worker `/sw.js`, per-device opt-in in Settings and a hint
in the chat) with pushes for new chat messages, plus a daily email for unread chat messages. Open: further occasions
(streak about to expire, question of the day, staff replies to reports/questions, new colleague, family birthdays
from `/api/family/today`) with per-occasion opt-in and quiet hours in the tenant time zone.

## 2. GEDCOM import/export (family edition) – partly done (2026-10-31)
Done: export as a ZIP (GEDCOM 5.5.1 + photos) of the persons the user sees, on the profile page and in the tree header.
Open: import. Import existing family trees (Ancestry, MyHeritage, Gramps) with duplicate detection (reuse `merge_persons` and the
moderation queue) so a new family tenant is filled in minutes. Export as a privacy argument ("your data is yours").

## 3. Live 1:1 duel – **done (2026-10-30)**
Two players from the waiting list play 5 identical questions live, with a shared 30 s countdown per question and a
side-by-side result after every question; normal points for both, +250 for the winner. Company and family.

## 4. Weekly digest via email / Teams / Slack (company)
Weekly summary: new colleagues, own rank, "you now know N faces" (learning coach), best question of the week.
Optional webhook posting the question of the day to a Teams/Slack channel with a deep link. Family: birthdays and
new tree entries (`familyOverrides` wording).

## 5. Stories about persons (family, optionally company "fun facts")
Short moderated anecdotes per person; they become questions ("Who is this story about?") and a timeline on the
person page – a memorial value for deceased persons. Needs `PurgeFamilyPerson` + privacy text updates.

## 6. Duel extras – partly done
Done: rematch ("Rematch!"/"Again!"), "1:1" leaderboard tab (duels played/won), chat after the duel. Open: direct
challenges to a specific person (invitation even when they are not on the waiting list), duel stats on the profile
(wins, streak, favourite opponent).

## 10. Chat step 2 – partly done (2026-10-31)
Done: group chats (family; name, picture, 1–4 moderators, history visibility for new members) and push notifications
plus a daily email for messages. Open: optional end-to-end encryption as `enc_version` 2 (per-device keys backed up
via passkeys; MLS for groups), parental oversight options for kids.

## 7. Live quiz for everyone
The lobby screen as quiz master, everyone plays along on their phone at the same time; live ranking after every
question, podium at the end. For company events/onboarding days and family gatherings. Builds on the lobby screen
and the duel realtime machinery.

## 8. Photo time travel
Several dated photos per person (childhood, old holiday pictures) → automatic questions ("Who is this? (photo from
1978)", "How old is grandma in this photo?"). Especially strong for families; childhood photos only exist as
hand-written own questions so far.

## 9. Knowledge map "Who do you know already?"
Overview from the learning coach data ("Marketing: 18 of 30 faces known", "Brandt branch: 12 of 20") with a
"Practise this group" button that asks targeted questions from that group. Shows new hires their progress.
