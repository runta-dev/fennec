------------------------------ MODULE RunStart ------------------------------
(***************************************************************************)
(* Starting one run on one computer: the start lock, the creator's launch  *)
(* and the scheduler's recovery pass.                                      *)
(*                                                                         *)
(* Sources:                                                                *)
(*  - internal/board/start.go TryStartLock: open(O_CREATE) the lock file,  *)
(*    then flock(LOCK_EX|LOCK_NB); release unlinks the file, then unlocks. *)
(*    The kernel drops a crashed holder's flock; the file stays.           *)
(*  - holdStart: the run's creator takes the lock before committing the    *)
(*    run, and launch keeps it until Launcher (StartRun) returns.          *)
(*  - internal/threadrunner/start.go StartRun: executor.Start, then        *)
(*    Reconcile(live), which can fail (board write error) and leave the    *)
(*    run "starting" with its session up.                                  *)
(*  - pickUp: the tick's session listing is read before the lock; under    *)
(*    the lock the run is re-read and, still starting, confirmed when the  *)
(*    listing showed it live, else started.                                *)
(*                                                                         *)
(* Callers: "creator" plus the members of Pickers, each running pickUp     *)
(* Ticks times (production: one scheduler per home, service LockService).  *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS Pickers,        \* scheduler-side callers of pickUp
          Ticks,          \* pickUp attempts per picker
          ReconcileFails, \* BOOLEAN: Reconcile(live) may fail
          Crashes         \* BOOLEAN: the creator may crash while it holds the lock

Procs == {"creator"} \cup Pickers

VARIABLES path,     \* inode the lock path names (0: no file)
          inodes,   \* inodes created so far
          fd,       \* fd[p]: inode p has open (0: none)
          held,     \* held[p]: p holds flock on fd[p]
          pc,       \* program counter per process
          run,      \* "none", "starting", "running"
          live,     \* the run's session is up
          starts,   \* sessions started
          snap,     \* snap[p]: listing showed the session live
          ticks

vars == <<path, inodes, fd, held, pc, run, live, starts, snap, ticks>>

Init ==
  /\ path = 0 /\ inodes = 0
  /\ fd = [p \in Procs |-> 0] /\ held = [p \in Procs |-> FALSE]
  /\ pc = [p \in Procs |-> IF p = "creator" THEN "open" ELSE "idle"]
  /\ run = "none" /\ live = FALSE /\ starts = 0
  /\ snap = [p \in Procs |-> FALSE]
  /\ ticks = [p \in Pickers |-> 0]

Goto(p, l) == pc' = [pc EXCEPT ![p] = l]

\* TryStartLock, first half: open (creating the file when there is none).
Open(p, next) ==
  /\ IF path = 0
     THEN /\ inodes' = inodes + 1 /\ path' = inodes + 1
          /\ fd' = [fd EXCEPT ![p] = inodes + 1]
     ELSE /\ fd' = [fd EXCEPT ![p] = path] /\ UNCHANGED <<inodes, path>>
  /\ Goto(p, next)

\* TryStartLock, second half: flock fails while another holds that inode.
Flock(p, won, lost) ==
  IF \E q \in Procs : q # p /\ held[q] /\ fd[q] = fd[p]
  THEN /\ fd' = [fd EXCEPT ![p] = 0] /\ Goto(p, lost) /\ UNCHANGED held
  ELSE /\ held' = [held EXCEPT ![p] = TRUE] /\ Goto(p, won) /\ UNCHANGED fd

\* release: unlink, then unlock and close.
Unlink(p, next) ==
  /\ path' = IF path = fd[p] THEN 0 ELSE path
  /\ Goto(p, next)
Unlock(p, next) ==
  /\ held' = [held EXCEPT ![p] = FALSE] /\ fd' = [fd EXCEPT ![p] = 0]
  /\ Goto(p, next)

Start(p, next) ==
  /\ live' = TRUE /\ starts' = starts + 1 /\ Goto(p, next)

\* Reconcile(live): takes the run to running, or (ReconcileFails) errors.
Reconcile(p, next) ==
  \/ /\ run' = (IF run = "starting" THEN "running" ELSE run) /\ Goto(p, next)
  \/ /\ ReconcileFails /\ Goto(p, next) /\ UNCHANGED run

Creator ==
  LET p == "creator" IN
  \/ pc[p] = "open"   /\ Open(p, "flock") /\ UNCHANGED <<held, run, live, starts, snap, ticks>>
  \/ pc[p] = "flock"  /\ Flock(p, "commit", "commit") /\ UNCHANGED <<path, inodes, run, live, starts, snap, ticks>>
  \/ pc[p] = "commit" /\ run' = "starting"
                      /\ Goto(p, IF held[p] THEN "start" ELSE "done")
                      /\ UNCHANGED <<path, inodes, fd, held, live, starts, snap, ticks>>
  \/ pc[p] = "start"  /\ Start(p, "reconcile") /\ UNCHANGED <<path, inodes, fd, held, run, snap, ticks>>
  \/ pc[p] = "reconcile" /\ Reconcile(p, "unlink") /\ UNCHANGED <<path, inodes, fd, held, live, starts, snap, ticks>>
  \/ pc[p] = "unlink" /\ Unlink(p, "unlock") /\ UNCHANGED <<inodes, fd, held, run, live, starts, snap, ticks>>
  \/ pc[p] = "unlock" /\ Unlock(p, "done") /\ UNCHANGED <<path, inodes, run, live, starts, snap, ticks>>
  \* A crash while holding: the kernel drops the flock, the file stays.
  \/ Crashes /\ pc[p] \in {"start", "reconcile"} /\ held[p]
     /\ held' = [held EXCEPT ![p] = FALSE] /\ fd' = [fd EXCEPT ![p] = 0]
     /\ Goto(p, "done") /\ UNCHANGED <<path, inodes, run, live, starts, snap, ticks>>

Picker(p) ==
  \/ pc[p] = "idle" /\ ticks[p] < Ticks /\ run = "starting"
     /\ snap' = [snap EXCEPT ![p] = live] /\ ticks' = [ticks EXCEPT ![p] = @ + 1]
     /\ Goto(p, "open") /\ UNCHANGED <<path, inodes, fd, held, run, live, starts>>
  \/ pc[p] = "open"  /\ Open(p, "flock") /\ UNCHANGED <<held, run, live, starts, snap, ticks>>
  \/ pc[p] = "flock" /\ Flock(p, "recheck", "idle") /\ UNCHANGED <<path, inodes, run, live, starts, snap, ticks>>
  \/ pc[p] = "recheck"
     /\ Goto(p, IF run # "starting" THEN "unlink" ELSE IF snap[p] THEN "reconcile" ELSE "start")
     /\ UNCHANGED <<path, inodes, fd, held, run, live, starts, snap, ticks>>
  \/ pc[p] = "start" /\ Start(p, "reconcile") /\ UNCHANGED <<path, inodes, fd, held, run, snap, ticks>>
  \/ pc[p] = "reconcile" /\ Reconcile(p, "unlink") /\ UNCHANGED <<path, inodes, fd, held, live, starts, snap, ticks>>
  \/ pc[p] = "unlink" /\ Unlink(p, "unlock") /\ UNCHANGED <<inodes, fd, held, run, live, starts, snap, ticks>>
  \/ pc[p] = "unlock" /\ Unlock(p, "idle") /\ UNCHANGED <<path, inodes, run, live, starts, snap, ticks>>

Next == Creator \/ \E p \in Pickers : Picker(p)

Spec == Init /\ [][Next]_vars

\* INV-R1. At most one process is inside the start lock's critical section
\* (holding it and not yet releasing: a holder between unlink and unlock is
\* done with the run).
MutualExclusion == Cardinality({p \in Procs : held[p] /\ pc[p] # "unlock"}) <= 1

\* INV-R3. The run's session is started at most once.
AtMostOneStart == starts <= 1
=============================================================================
