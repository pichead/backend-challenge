# Part 2: Lottery Search System (design proposal)

Design only, no code, as the brief requires. Figures marked _estimate_ come from reasoning about data sizes and typical database behaviour. They are not measurements, and section 9 says how to confirm them.

## 1. Problem and assumptions

- 10 million tickets. Each ticket has a 6-digit number (`000000` to `999999`).
- A search pattern has 6 characters, each a digit or `*` (any single digit). Examples: `****23`, `1****5`, `123***`.
- Users who search the same pattern at the same time must not be given the same ticket.

Assumptions I am making, because the brief does not say:

1. A ticket is a physical item with its own ID. Ten million tickets share only one million possible numbers, so the same number appears on about 10 tickets on average. Two tickets with the same number are different tickets.
2. "Giving a ticket to a user" means holding it for a short time (a reservation) so that the user can buy it. A reservation that is not paid for in time is released.
3. A request asks for a small number of tickets (for example up to 10, as one page of results), not for every match.
4. Reads (searching) are much more frequent than purchases, but both can be bursty, for example when a draw is announced.

## 2. Two facts that shape the design

**The number space is tiny.** There are only 1,000,000 possible numbers, and 11^6 (about 1.77 million) possible patterns. A pattern with `w` wildcards matches at most `10^w` numbers, and never more than one million. The size of the ticket table (10 million) does not make a pattern match more numbers, it only adds duplicates. So searching is a small problem as long as we never scan the whole ticket table.

**The hard part is not the search, it is the allocation.** Two users with the same pattern look at the same candidate tickets. Without a rule, both can be shown (and try to buy) the same ticket. The design must make "pick a ticket and mark it as taken" one atomic step.

## 3. Storage choice

**Recommendation: PostgreSQL** (one primary, one or more read replicas, managed or self-hosted).

Reasons:

| Need | How PostgreSQL meets it |
| --- | --- |
| No duplicate allocation | Row locks plus `SELECT ... FOR UPDATE SKIP LOCKED` hand each concurrent request different rows, without making requests wait for each other. This is the standard way to build a work queue in SQL. |
| Money and tickets must be correct | ACID transactions, constraints, and a single source of truth. Reservation and purchase can be in one transaction with the payment record. |
| Fast pattern search | B-tree indexes (including on an expression such as a reversed string) and GIN indexes on integer arrays, which can be combined. |
| Size | 10 million narrow rows is roughly 1 GB of table data and a few hundred MB per index (_estimate_). All of it fits in the RAM of one ordinary database server, so reads rarely touch disk. |
| Operations | Mature backup, point-in-time recovery, replication, monitoring, and a large hiring pool. |

Alternatives I considered:

| Option | Why not the first choice |
| --- | --- |
| MongoDB | Atomic claim of one document is easy (`findOneAndUpdate` with a status filter), but there is no "skip locked rows" mode, so claiming several tickets needs a retry loop. Wildcard matching on a string field only uses an index for a fixed prefix. It would work for allocation, but search is weaker. |
| Redis | Excellent speed and atomic scripts, but the data is only as durable as the persistence settings, and the data model (sets per pattern) does not fit 1.77 million possible patterns well. It is a good cache, not the source of truth for sold tickets. |
| Elasticsearch / OpenSearch | Strong at wildcard text search, but searching is not our bottleneck, and it has no transactional allocation. We would still need a second store for correctness. |
| A distributed lock per pattern | Does not solve the problem. See section 6.3. |

## 4. Data model

One main table, `tickets`:

| Column | Type | Purpose |
| --- | --- | --- |
| `id` | bigint, primary key | Ticket identity. |
| `number` | char(6) | The 6 digits, as text (keeps leading zeros). |
| `signature` | smallint[] (6 elements) | Digit-by-position signature used by the general index (see 5.3). |
| `status` | enum: `AVAILABLE`, `RESERVED`, `SOLD` | Ticket state. |
| `reservation_id` | uuid, nullable | Which reservation holds the ticket. |
| `reserved_until` | timestamptz, nullable | When the reservation expires. |
| `owner_id` | bigint, nullable | Buyer, set when `SOLD`. |
| `shuffle_key` | int | A random number fixed at load time. Used to spread contention (section 8.2). |

A second small table, `reservations` (`id`, `user_id`, `request_id` unique, `created_at`, `expires_at`, `state`), records who asked and makes retries safe (section 6.5).

State machine of a ticket:

```
AVAILABLE --reserve--> RESERVED --confirm (paid, before expiry)--> SOLD
    ^                      |
    +---- release / expiry-+
```

`SOLD` is terminal. Every change of state is a single `UPDATE` whose `WHERE` clause names the state it expects, so a transition can only happen once.

## 5. Searching with wildcards

### 5.1 Validate and normalize

Accept exactly 6 characters from `0-9` and `*`. Anything else is rejected before it reaches the database. This also removes any risk of injecting wildcards or SQL, because the pattern is turned into bound parameters, never pasted into a query string.

A pattern with no digits (`******`) matches everything. It is allowed, but it is the cheapest to answer: take the first available tickets.

### 5.2 Choose the cheapest index for the pattern

The service looks at the shape of the pattern and picks one of three access paths:

| Pattern shape | Access path | Examples from the brief |
| --- | --- | --- |
| Starts with fixed digits (a prefix of length 1 to 6) | **B-tree on `number`**. The prefix `123` becomes the range `123000` to `123999`. Remaining fixed digits are checked on the rows found. | `123***` is one range scan. `1****5` is the range for `1`, filtered on the last digit. |
| No fixed prefix, but ends with fixed digits | **B-tree on the reversed number** (an expression index). The suffix `23` becomes a prefix `32` on the reversed text. | `****23` is a range scan on `32`. |
| Wildcards at both ends, fixed digits only in the middle | **GIN index on the position signature** (5.3). | `*12***`, `**4*7*`. |

The first two paths are plain range scans on a sorted index, which is the fastest thing a database does. They cover the common patterns in the brief. The third path covers everything else, and could on its own cover all patterns, so the first two are optimizations rather than requirements.

### 5.3 The general index: a position signature

For each ticket, store an integer array with one element per digit, encoding position and value together: element value `position * 10 + digit`, so `123456` becomes `{1, 12, 23, 34, 45, 56}` (positions counted from 0, so the first element is `0*10+1 = 1`).

A pattern then becomes "the ticket's array must contain all of these elements". For `*12***` the wanted elements are `{11, 22}` (digit 1 at position 1, digit 2 at position 2). PostgreSQL's GIN index supports exactly this containment test, by keeping a list of ticket IDs for each element and intersecting the lists for the elements we ask for. More fixed digits means more lists to intersect, so the answer set gets smaller and faster to compute.

This is an inverted index, the same structure that full-text search engines use, applied to digit positions.

### 5.4 Fetch only what is needed

Because a request wants only a few tickets (assumption 3), the query ends with `LIMIT n`. The database stops as soon as it has found `n` available, unlocked tickets. For a pattern with many matches it examines very few rows. We never count or list all matches. If the product needs a "how many tickets match" figure, it should come from a cheap approximate source (section 8.4), not from counting rows on every search.

### 5.5 Cost summary

| Pattern | Matching numbers | Access path | Work |
| --- | --- | --- | --- |
| `123456` | 1 | B-tree, exact | About 10 tickets, a few page reads |
| `123***` | 1,000 | B-tree range | Stops after `n` available tickets |
| `1****5` | 10,000 | B-tree range on `1`, filter last digit | Stops after about `10 * n` rows, since 1 in 10 pass the filter |
| `****23` | 10,000 | Reversed B-tree range | Stops after `n` available tickets |
| `*12***` | 10,000 | GIN, 2 element lists | Intersects two lists of about 1 million tickets, _estimate_ tens of milliseconds |
| `******` | 1,000,000 | Any | Stops after `n` available tickets |

## 6. Allocation: reserve atomically

A request to reserve `n` tickets for a pattern runs as one short transaction:

1. Select up to `n` tickets that match the pattern, are `AVAILABLE`, and are **not locked by anyone else**: `FOR UPDATE SKIP LOCKED`.
2. In the same statement, set them to `RESERVED` with a new `reservation_id` and `reserved_until` (now plus the hold time, for example 5 minutes).
3. Return the tickets. Commit.

When the transaction commits, the tickets are `RESERVED`, so no later search for any pattern can select them.

### 6.1 Why two users never get the same ticket

- A row lock lets only one transaction change a ticket at a time.
- `SKIP LOCKED` means a second transaction does not wait for a locked row and does not take it. It moves on to the next matching ticket. Two simultaneous requests for the same pattern therefore get disjoint sets, and neither waits for the other.
- If a ticket changed state after the scan but before the lock was acquired (another request finished first), PostgreSQL re-checks the `WHERE` clause on the latest version of the row once it has the lock (under the default `READ COMMITTED` level). A ticket that is no longer `AVAILABLE` is dropped from the result.
- The check and the change are one statement, so there is no gap between "is it free?" and "take it" for another request to slip into.

### 6.2 Overlapping patterns are handled too

The brief asks only about the same pattern, but real users search different patterns that overlap (`12****` and `1****5` both match `12xxx5`). Locks are on **tickets**, not on patterns, so overlap is handled for free.

### 6.3 Why not a lock per pattern

A lock or mutex per pattern would serialize everyone searching the same pattern (slow), would still allow two different overlapping patterns to hand out the same ticket (incorrect), and would need a distributed lock service, which adds a failure mode. Row-level locking is both faster and correct.

### 6.4 Confirming a purchase

When the user pays, one statement changes `RESERVED` to `SOLD` where `reservation_id` matches and `reserved_until` is still in the future. If it updates fewer rows than expected, the hold expired (or was released), and the user is told to search again. This prevents selling a ticket whose hold ran out and was given to someone else.

### 6.5 Retries are safe

The client sends a unique `request_id`. The `reservations` table has a unique constraint on it. A retry after a timeout finds the existing reservation and returns the same tickets instead of reserving new ones, so a flaky network cannot make one user hold many tickets by accident.

### 6.6 Releasing held tickets

- **Normal expiry**: a background job runs every 30 seconds and returns tickets with `status = RESERVED` and `reserved_until < now()` to `AVAILABLE`. A partial index on `reserved_until` where `status = 'RESERVED'` keeps this job cheap, however large the table is.
- **User cancels or the session ends**: an explicit release, using the same guarded `UPDATE`.
- **Application crash after reserving**: nothing special is needed. The hold simply expires.

## 7. Failure cases

| Failure | Result |
| --- | --- |
| Two requests, same pattern, same moment | Disjoint ticket sets (6.1). |
| App server dies mid-request | The transaction rolls back, or the hold expires. No ticket is lost. |
| Database primary fails over | With synchronous replication for the primary and standby, a committed reservation survives the failover. With asynchronous replication, the last moments of reservations could be lost, so a sold ticket could appear available again. For money, use synchronous replication and accept slightly slower writes. |
| User pays after the hold expired | The guarded confirm fails (6.4). The payment is refunded or the user is offered other tickets. |
| Pattern with no free tickets | An empty result, reported as "no tickets left for this pattern". |

## 8. Performance and scaling

### 8.1 Sizes (_estimate_)

| Item | Size |
| --- | --- |
| `tickets` table, 10 million rows of about 100 bytes | about 1 GB |
| B-tree on `number` | about 300 MB |
| B-tree on reversed number | about 300 MB |
| GIN position signature | about 200 to 400 MB |
| Total | about 2 GB, so it fits in memory on a small server |

### 8.2 Contention on popular patterns

If everyone searches `777***` and each query walks the same index range from the start, the first few rows are locked all the time, and each request has to skip over them before finding free ones. To avoid this, spread the starting point: each request begins its scan at a random position in the pattern's range (using `shuffle_key`) and wraps around. This also makes allocation fairer, because it is not always the lowest-numbered tickets that go first.

### 8.3 Scaling out

- **Reads and previews** go to read replicas.
- **Reservations** go to the primary. They are small writes (a few rows each). A single modern server can do thousands of these per second (_estimate_), far above realistic lottery traffic.
- If one primary were ever not enough, **partition `tickets` by the first digit of the number** (10 partitions). Patterns with a fixed first digit touch one partition. Patterns that start with `*` touch all ten in parallel. Reservations in different partitions never contend.

### 8.4 Cheap counts and previews

Many users only need "are there tickets for this pattern?" or a rough count. An in-memory array of 1,000,000 counters (available tickets per number, about 4 MB) answers this by looping over the numbers the pattern allows (at most `10^w`), without touching the database. It is approximate (it can be a few seconds out of date), so it is only for display. The reservation step stays the single source of truth.

### 8.5 Targets and trade-offs

- Target: search plus reserve under 50 ms at the 99th percentile for typical patterns, and under 200 ms for the worst general-index patterns (_estimate_, to be confirmed).
- Trade-off: three indexes cost extra write time and disk. Tickets are loaded once and then only change status, so writes are rare and small, and this is a good trade.
- Trade-off: a hold time that is too long locks tickets away from other users, and one that is too short makes users lose tickets while paying. Start with 5 minutes and tune from data.

## 9. How I would verify this

1. Load 10 million generated tickets (with duplicates, as in assumption 1).
2. Run `EXPLAIN (ANALYZE, BUFFERS)` for each pattern shape in 5.5 and check that the planned access path matches the table, and that buffers read stay small.
3. Load test with 500 to 1,000 concurrent clients, many using the **same** pattern. Record every ticket ID each client is given, then assert two things:
   - no ticket ID was given to two different clients, and the number of `RESERVED` tickets equals the total number handed out;
   - latency stays inside the targets above.
4. Kill the application mid-reservation and during the expiry job, and check that no ticket stays `RESERVED` after its time.
5. Fail over the primary during the load test and check that no sold ticket becomes available.

## 10. Summary

- Store tickets in **PostgreSQL**.
- Search by turning the wildcard pattern into the cheapest index access: a prefix range, a suffix range on a reversed index, or a GIN lookup on digit positions. Stop after `n` rows.
- Allocate with **one atomic statement**: select matching, available, unlocked tickets with `FOR UPDATE SKIP LOCKED` and mark them `RESERVED` with an expiry. Concurrent users get different tickets, overlapping patterns are safe, and nobody waits.
- Confirm only while the hold is valid, release expired holds with a background job, and make requests idempotent with a request ID.
