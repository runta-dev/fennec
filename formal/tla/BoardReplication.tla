-------------------------- MODULE BoardReplication --------------------------
(***************************************************************************)
(* Board replication between client replicas (Macs) and the cloud board,  *)
(* modeled on internal/board/replica.go (commit, Sync, materializeObjects) *)
(* and the client loop in internal/cli/board_replication.go.               *)
(*                                                                         *)
(* Every write is a Mutation stamped with a Lamport clock (Version{Clock,  *)
(* Origin}). Fields merge last-writer-wins by `newer`: higher clock, then  *)
(* higher origin; on an exact tie the event earlier in the journal stays.  *)
(* A replica skips an incoming event whose clock is <= Seen[origin] and    *)
(* otherwise appends it and sets Seen[origin] := event.Clock.              *)
(*                                                                         *)
(* A client round is two steps, so local writes can land in between:       *)
(*   Send(c): the client sends the first Batch events (journal order)      *)
(*     above its cursor; the cloud applies them, sorted by (origin,clock), *)
(*     and answers with the first Batch events above the client's Seen.    *)
(*   Recv(c): the client applies the answer and adopts the cloud's Seen as *)
(*     its cursor (peerSeen = incoming.Seen).                              *)
(* Lose(c) drops an answer, as a timed-out exchange does.                  *)
(*                                                                         *)
(* Switches:                                                               *)
(*   Stamp  - how the cloud stores an accepted routing event:              *)
(*            "plain"   as received;                                       *)
(*            "bump"    with its clock rewritten to state.Clock+1 when it  *)
(*                      is not already ahead, Seen[origin] following the   *)
(*                      rewritten clock (production: COD-91, replica.go    *)
(*                      "event.Clock = state.Clock + 1");                  *)
(*            "restamp" the suggested fix: stored as a new cloud-origin    *)
(*                      event at state.Clock+1, while Seen[origin] keeps   *)
(*                      the claim's own clock.                             *)
(*   Filter - the cloud rejects a routing claim by a device that is not    *)
(*            the current owner unless it is a takeover (FEN-697,          *)
(*            allowCloudRoutingMutation); the rejected event's clock is    *)
(*            still acknowledged in Seen. Lease expiry is folded into the  *)
(*            nondeterministic takeover flag.                              *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets, TLC

CONSTANTS Clients,    \* set of client replica ids (naturals, > Cloud)
          Cloud,      \* the cloud replica id (a natural)
          MaxWrites,  \* bound on the total number of local writes
          Batch,      \* events per sync page (syncBatchBytes / 4096 cap)
          Stamp,      \* "plain", "bump" or "restamp", see header
          Filter      \* BOOLEAN, see header

ASSUME Cloud \notin Clients /\ MaxWrites \in Nat /\ Batch \in Nat \ {0}
ASSUME Stamp \in {"plain", "bump", "restamp"} /\ Filter \in BOOLEAN

Replicas == Clients \cup {Cloud}
Fields   == {"routing", "data"}
NoReply  == [none |-> TRUE]

VARIABLES journal,   \* journal[r]: Seq of events, in append order
          clock,     \* clock[r]: Lamport clock (ReplicaState.Clock)
          seen,      \* seen[r][o]: ReplicaState.Seen
          cursor,    \* cursor[c][o]: the client's peerSeen (cloud's Seen)
          inflight,  \* inflight[c]: the cloud's answer not yet applied
          writes,    \* number of local writes so far
          rejected,  \* ghost: uids of routing events the cloud rejected
          accepted   \* ghost: val of the routing claim the cloud accepted last

vars == <<journal, clock, seen, cursor, inflight, writes, rejected, accepted>>

Max(a, b) == IF a > b THEN a ELSE b
Min(a, b) == IF a < b THEN a ELSE b

\* Events carry uid = <<origin, clock at commit>>, which survives a rewrite
\* of the clock; val identifies the write for the merge check.
Event == [uid: Replicas \X Nat, origin: Replicas, clock: Nat,
          field: Fields, val: Replicas \X Nat, takeover: BOOLEAN]

Newer(a, b) == a.clock > b.clock \/ (a.clock = b.clock /\ a.origin > b.origin)

\* materializeObjects: per field, the first journal entry that no other
\* entry is newer than.
Winner(j, f) ==
  LET idx == {i \in DOMAIN j : j[i].field = f}
  IN IF idx = {} THEN <<>>
     ELSE j[CHOOSE i \in idx : /\ \A k \in idx : ~Newer(j[k], j[i])
                               /\ \A k \in idx : k < i => Newer(j[i], j[k])].val

View(j) == [f \in Fields |-> Winner(j, f)]

\* The routing owner is the device whose claim currently wins.
Owner(j) == LET w == Winner(j, "routing") IN IF w = <<>> THEN Cloud ELSE w[1]

Above(j, s) == SelectSeq(j, LAMBDA e : e.clock > s[e.origin])
Page(j, s)  == LET a == Above(j, s) IN SubSeq(a, 1, Min(Batch, Len(a)))

Less(a, b) == a.origin < b.origin \/ (a.origin = b.origin /\ a.clock < b.clock)
RECURSIVE Insert(_, _), Sort(_)
Insert(e, s) == IF s = <<>> THEN <<e>>
                ELSE IF Less(e, Head(s)) THEN <<e>> \o s
                ELSE <<Head(s)>> \o Insert(e, Tail(s))
Sort(s) == IF s = <<>> THEN <<>> ELSE Insert(Head(s), Sort(Tail(s)))

Accept(j, e) == ~Filter \/ e.field # "routing" \/ e.takeover
                \/ Owner(j) = Cloud \/ Owner(j) = e.origin

\* Store.Sync's loop over sorted incoming events.
\* st = [j, clk, sn, rej, acc]: journal, clock, Seen and the two ghosts.
Stored(st, e, isCloud) ==
  IF ~isCloud \/ e.field # "routing" THEN e
  ELSE CASE Stamp = "bump" /\ e.clock <= st.clk -> [e EXCEPT !.clock = st.clk + 1]
         [] Stamp = "restamp" -> [e EXCEPT !.clock = Max(st.clk, e.clock) + 1, !.origin = Cloud]
         [] OTHER -> e

RECURSIVE Apply(_, _, _)
Apply(st, evs, isCloud) ==
  IF evs = <<>> THEN st ELSE
  LET e == Head(evs) IN
  IF e.clock <= st.sn[e.origin] THEN Apply(st, Tail(evs), isCloud)
  ELSE IF isCloud /\ ~Accept(st.j, e) THEN
    Apply([st EXCEPT !.sn[e.origin] = e.clock, !.clk = Max(st.clk, e.clock),
                     !.rej = @ \cup {e.uid}], Tail(evs), isCloud)
  ELSE
    LET e2  == Stored(st, e, isCloud)
        ack == IF Stamp = "bump" THEN e2.clock ELSE e.clock
        sn2 == [st.sn EXCEPT ![e.origin] = ack]
    IN Apply([j |-> Append(st.j, e2), clk |-> Max(st.clk, e2.clock),
              sn |-> IF e2.origin # e.origin
                     THEN [sn2 EXCEPT ![Cloud] = e2.clock] ELSE sn2,
              rej |-> st.rej,
              acc |-> IF isCloud /\ e.field = "routing" THEN e.val ELSE st.acc],
             Tail(evs), isCloud)

Init ==
  /\ journal  = [r \in Replicas |-> <<>>]
  /\ clock    = [r \in Replicas |-> 0]
  /\ seen     = [r \in Replicas |-> [o \in Replicas |-> 0]]
  /\ cursor   = [c \in Clients |-> [o \in Replicas |-> 0]]
  /\ inflight = [c \in Clients |-> NoReply]
  /\ writes   = 0
  /\ rejected = {}
  /\ accepted = <<>>

\* Store.commit: one local write of field f. Only clients claim routing.
Write(r, f, tk) ==
  /\ writes < MaxWrites
  /\ f = "routing" => r \in Clients
  /\ tk => f = "routing"
  /\ LET n == clock[r] + 1
         e == [uid |-> <<r, n>>, origin |-> r, clock |-> n, field |-> f,
               val |-> <<r, n>>, takeover |-> tk]
     IN /\ journal' = [journal EXCEPT ![r] = Append(@, e)]
        /\ clock'   = [clock EXCEPT ![r] = n]
        /\ seen'    = [seen EXCEPT ![r][r] = n]
  /\ writes' = writes + 1
  /\ UNCHANGED <<cursor, inflight, rejected, accepted>>

Send(c) ==
  /\ inflight[c] = NoReply
  /\ LET st == Apply([j |-> journal[Cloud], clk |-> clock[Cloud],
                      sn |-> seen[Cloud], rej |-> rejected, acc |-> accepted],
                     Sort(Page(journal[c], cursor[c])), TRUE)
     IN /\ journal'  = [journal EXCEPT ![Cloud] = st.j]
        /\ clock'    = [clock EXCEPT ![Cloud] = st.clk]
        /\ seen'     = [seen EXCEPT ![Cloud] = st.sn]
        /\ rejected' = st.rej
        /\ accepted' = st.acc
        /\ inflight' = [inflight EXCEPT ![c] = [events |-> Page(st.j, seen[c]),
                                                 sn |-> st.sn]]
  /\ UNCHANGED <<cursor, writes>>

Recv(c) ==
  /\ inflight[c] # NoReply
  /\ LET st == Apply([j |-> journal[c], clk |-> clock[c], sn |-> seen[c],
                      rej |-> rejected, acc |-> accepted], Sort(inflight[c].events), FALSE)
     IN /\ journal' = [journal EXCEPT ![c] = st.j]
        /\ clock'   = [clock EXCEPT ![c] = st.clk]
        /\ seen'    = [seen EXCEPT ![c] = st.sn]
  /\ cursor'   = [cursor EXCEPT ![c] = inflight[c].sn]
  /\ inflight' = [inflight EXCEPT ![c] = NoReply]
  /\ UNCHANGED <<writes, rejected, accepted>>

Lose(c) ==
  /\ inflight[c] # NoReply
  /\ inflight' = [inflight EXCEPT ![c] = NoReply]
  /\ UNCHANGED <<journal, clock, seen, cursor, writes, rejected, accepted>>

Next ==
  \/ \E r \in Replicas, f \in Fields, tk \in BOOLEAN : Write(r, f, tk)
  \/ \E c \in Clients : Send(c) \/ Recv(c) \/ Lose(c)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
(* Invariants *)

TypeOK ==
  /\ \A r \in Replicas : \A i \in DOMAIN journal[r] : journal[r][i] \in Event
  /\ writes \in 0..MaxWrites

\* INV-B0. The cloud never acknowledges a clock its origin has not reached.
\* Every skip decision (`event.Clock <= Seen[origin]`) relies on this.
SeenNotAhead == \A c \in Clients : seen[Cloud][c] <= clock[c]

\* INV-B1. Acknowledged means stored: every event a client wrote at or below
\* the cloud's cursor for that client is in the cloud journal, unless the
\* cloud rejected it on purpose (Filter).
AckedIsStored ==
  \A c \in Clients : \A i \in DOMAIN journal[c] :
    LET e == journal[c][i] IN
      (e.origin = c /\ e.uid[2] <= seen[Cloud][c] /\ e.uid \notin rejected)
        => \E k \in DOMAIN journal[Cloud] : journal[Cloud][k].uid = e.uid

\* INV-B3. Per origin, journal order is clock order. Paging a prefix of the
\* journal (Sync's More) therefore never skips a clock: gap-free batches.
OriginMonotone ==
  \A r \in Replicas : \A i, k \in DOMAIN journal[r] :
    (i < k /\ journal[r][i].origin = journal[r][k].origin)
      => journal[r][i].clock < journal[r][k].clock

\* INV-B4. Drained means converged: when no answer is in flight and neither
\* side has anything to send by its cursors, every replica materializes the
\* same board.
Drained ==
  \A c \in Clients : /\ inflight[c] = NoReply
                     /\ Above(journal[c], cursor[c]) = <<>>
                     /\ Above(journal[Cloud], seen[c]) = <<>>

ConvergedWhenDrained ==
  Drained => \A c \in Clients : View(journal[c]) = View(journal[Cloud])

\* INV-B6 (COD-91). The routing claim the cloud accepted last is the one its
\* board materializes: an accepted takeover is never outranked by the
\* previous owner's older routing write.
AcceptedClaimWins ==
  accepted = <<>> \/ Winner(journal[Cloud], "routing") = accepted

\* INV-B5. The cloud holds each logical write at most once.
CloudUidsUnique ==
  \A i, k \in DOMAIN journal[Cloud] :
    i # k => journal[Cloud][i].uid # journal[Cloud][k].uid
=============================================================================
