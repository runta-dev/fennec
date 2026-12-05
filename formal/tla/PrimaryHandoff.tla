--------------------------- MODULE PrimaryHandoff ---------------------------
(***************************************************************************)
(* Which Mac starts a run routed "local" while routing changes hands.      *)
(*                                                                         *)
(* Sources:                                                                *)
(*  - internal/board/start.go beginAt: a run gets Location "local" or      *)
(*    "cloud", never a device.                                             *)
(*  - internal/threadrunner/runner.go: each scheduler tick reads           *)
(*    LocalControl() once (line ~343) and later calls pickUp with it.      *)
(*  - internal/threadrunner/start.go pickUp: on a Mac it starts a          *)
(*    "starting" run routed local when control.Primary is set.             *)
(*  - internal/cli/board_replication.go: after a caught-up exchange the    *)
(*    loop sets Primary := mayClaimBoardPrimary, i.e. local routing        *)
(*    Device = this Mac; that happens after Store.Sync has applied the     *)
(*    whole answer (new runs and routing alike).                           *)
(*  - internal/board/replica.go allowCloudRoutingMutation: the cloud takes *)
(*    a claim with takeover, or when it judges the lease stale; it rejects *)
(*    other claims but the claimer keeps its own write locally (see        *)
(*    BoardReplication.tla, ConvergedWhenDrained).                         *)
(*                                                                         *)
(* One run is filed on the cloud. Starting is two steps per Mac, as in the *)
(* scheduler: Tick reads Primary, PickUp starts the run if that reading    *)
(* was set and the Mac's replica shows the run still starting.             *)
(*                                                                         *)
(* RunDevice = TRUE models the suggested fix: the cloud records the        *)
(* routing Device on the run when it files it and a Mac only starts runs   *)
(* naming it.                                                              *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS Macs,        \* set of Mac ids (naturals > 0); 0 means no device
          Claims,      \* bound on routing claims
          PlainClaims, \* BOOLEAN: Macs may claim a lease they judge stale
          RunDevice    \* BOOLEAN, see header

None == 0

VARIABLES owner,      \* routing Device on the cloud board
          view,       \* view[m]: routing Device in Mac m's replica
          claim,      \* claim[m]: m wrote a claim not yet sent; "no", "plain", "takeover"
          primary,    \* primary[m]: m's local-control Primary
          synced,     \* synced[m]: m applied an answer and has not recomputed Primary
          snap,       \* snap[m]: Primary as m's current scheduler tick read it
          cloudRun,   \* run state on the cloud: "none", "starting", "running"
          runDev,     \* Device recorded on the run when filed (RunDevice)
          macRun,     \* macRun[m]: run state in m's replica
          started,    \* started[m]: m started the run's session
          claims

vars == <<owner, view, claim, primary, synced, snap, cloudRun, runDev, macRun,
          started, claims>>

Init ==
  /\ \E o \in Macs : owner = o /\ view = [m \in Macs |-> o]
                     /\ primary = [m \in Macs |-> m = o]
  /\ claim = [m \in Macs |-> "no"]
  /\ synced = [m \in Macs |-> FALSE]
  /\ snap = [m \in Macs |-> FALSE]
  /\ cloudRun = "none" /\ runDev = None
  /\ macRun = [m \in Macs |-> "none"]
  /\ started = [m \in Macs |-> FALSE]
  /\ claims = 0

\* fen takeover (takeover) or a claim on a lease this Mac judges stale
\* (plain; with clock skew the cloud may disagree).
Claim(m, kind) ==
  /\ claims < Claims /\ claim[m] = "no" /\ view[m] # m
  /\ kind = "plain" => PlainClaims
  /\ claim' = [claim EXCEPT ![m] = kind]
  /\ view' = [view EXCEPT ![m] = m]
  /\ claims' = claims + 1
  /\ UNCHANGED <<owner, primary, synced, snap, cloudRun, runDev, macRun, started>>

\* The cloud files a request; beginAt routes it local.
File ==
  /\ cloudRun = "none"
  /\ cloudRun' = "starting"
  /\ runDev' = owner
  /\ UNCHANGED <<owner, view, claim, primary, synced, snap, macRun, started, claims>>

\* One exchange: the Mac's writes go up, the cloud's board comes down, all
\* applied under one board lock. A rejected plain claim stays in the Mac's
\* replica (its own write outranks or ties the owner's older write).
Sync(m) == \E ok \in BOOLEAN :
  /\ ~synced[m]
  /\ LET accepted == claim[m] = "takeover" \/ (claim[m] = "plain" /\ ok)
         newOwner == IF claim[m] # "no" /\ accepted THEN m ELSE owner
         upRun    == IF macRun[m] = "running" THEN "running" ELSE cloudRun
     IN /\ owner' = newOwner
        /\ cloudRun' = upRun
        /\ macRun' = [macRun EXCEPT ![m] = upRun]
        /\ view' = [view EXCEPT ![m] = IF claim[m] = "plain" /\ ~accepted
                                         THEN m ELSE newOwner]
  /\ claim' = [claim EXCEPT ![m] = "no"]
  /\ synced' = [synced EXCEPT ![m] = TRUE]
  /\ UNCHANGED <<primary, snap, runDev, started, claims>>

\* The replication loop after a caught-up exchange.
Recompute(m) ==
  /\ synced[m]
  /\ primary' = [primary EXCEPT ![m] = view[m] = m]
  /\ synced' = [synced EXCEPT ![m] = FALSE]
  /\ UNCHANGED <<owner, view, claim, snap, cloudRun, runDev, macRun, started, claims>>

Tick(m) ==
  /\ snap' = [snap EXCEPT ![m] = primary[m]]
  /\ UNCHANGED <<owner, view, claim, primary, synced, cloudRun, runDev, macRun, started, claims>>

\* pickUp: lock free (each Mac has its own start lock), run still starting
\* in this replica, control read as Primary at the start of the tick.
PickUp(m) ==
  /\ snap[m] /\ macRun[m] = "starting" /\ ~started[m]
  /\ RunDevice => runDev = m
  /\ started' = [started EXCEPT ![m] = TRUE]
  /\ macRun' = [macRun EXCEPT ![m] = "running"]
  /\ UNCHANGED <<owner, view, claim, primary, synced, snap, cloudRun, runDev, claims>>

Next ==
  \/ File
  \/ \E m \in Macs : \/ Claim(m, "plain") \/ Claim(m, "takeover")
                     \/ Sync(m) \/ Recompute(m) \/ Tick(m) \/ PickUp(m)

Spec == Init /\ [][Next]_vars

\* INV-H1. At most one Mac starts a given run's session.
AtMostOneStart == Cardinality({m \in Macs : started[m]}) <= 1

\* INV-H2. At most one Mac is Primary at a time.
AtMostOnePrimary == Cardinality({m \in Macs : primary[m]}) <= 1
=============================================================================
