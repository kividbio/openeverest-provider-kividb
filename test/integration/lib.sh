#!/usr/bin/env bash
# Shell helpers for the chainsaw suites' script steps. Each step sources this
# file; chainsaw runs scripts in the test's directory and sets $NAMESPACE to
# the test's namespace.
set -eu

NS=${NAMESPACE:?chainsaw sets NAMESPACE}

kc() { kubectl -n "$NS" "$@"; }

log() { echo "$(date -u +%T) $*"; }

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

# expect_eq <got> <want> <what>
expect_eq() {
  if [ "$1" != "$2" ]; then
    fail "$3: want '$2', got '$1'"
  fi
  log "ok: $3 = '$1'"
}

# expect_same <got> <want> <what>: like expect_eq, without printing the
# values (for secrets).
expect_same() {
  if [ "$1" != "$2" ]; then
    fail "$3: the values differ"
  fi
  log "ok: $3 (same value)"
}

# expect_match <got> <extended regexp> <what>
expect_match() {
  if ! printf '%s' "$1" | grep -Eq -- "$2"; then
    fail "$3: want a match for /$2/, got '$1'"
  fi
  log "ok: $3 matches /$2/"
}

# cond <instance> <condition type>: the condition's status.
cond() {
  kc get instance "$1" -o jsonpath="{.status.conditions[?(@.type==\"$2\")].status}"
}

# wait_ready <instance> [seconds]: the provider has seen the latest spec and
# reports the instance Ready and no longer reconciling.
wait_ready() {
  local name=$1 timeout=${2:-900} start
  start=$(date +%s)
  while :; do
    local gen obs ready rec
    gen=$(kc get instance "$name" -o jsonpath='{.metadata.generation}')
    obs=$(kc get instance "$name" -o jsonpath='{.status.observedGeneration}')
    ready=$(cond "$name" Ready)
    rec=$(cond "$name" Reconciling)
    if [ "$gen" = "$obs" ] && [ "$ready" = True ] && [ "$rec" = False ]; then
      log "$name ready (generation $gen)"
      return 0
    fi
    if [ $(($(date +%s) - start)) -gt "$timeout" ]; then
      kc get instance "$name" -o yaml || true
      kc get kividbcluster "$name" -o yaml || true
      kc get pods -o wide || true
      fail "$name not ready after ${timeout}s (generation $gen/$obs ready=$ready reconciling=$rec)"
    fi
    sleep 5
  done
}

# wait_until <seconds> <description> <command...>: retry until the command
# succeeds.
wait_until() {
  local timeout=$1 what=$2 start
  shift 2
  start=$(date +%s)
  until "$@" >/dev/null 2>&1; do
    if [ $(($(date +%s) - start)) -gt "$timeout" ]; then
      fail "timed out after ${timeout}s waiting for $what"
    fi
    sleep 5
  done
  log "ok: $what"
}

# conn_secret <instance>: the name of the connection Secret.
conn_secret() {
  kc get instance "$1" -o jsonpath='{.status.connectionSecretRef.name}'
}

# secret_value <secret> <key>
secret_value() {
  kc get secret "$1" -o jsonpath="{.data.$2}" | base64 -d
}

# secret_ca <secret>: the ca.crt key of a Secret (the dot needs escaping in
# jsonpath).
secret_ca() {
  kc get secret "$1" -o jsonpath='{.data.ca\.crt}' | base64 -d
}

# rcli <instance> <redis-cli args...>: runs redis-cli in the client pod
# against the host, port and password of the instance's connection Secret.
# With scheme rediss it connects with TLS and checks the server certificate
# against the Secret's ca.crt.
rcli() {
  local name=$1 sec host port pass
  shift
  sec=$(conn_secret "$name")
  host=$(secret_value "$sec" host)
  port=$(secret_value "$sec" port)
  pass=$(secret_value "$sec" password)
  if [ "$(secret_value "$sec" scheme)" = rediss ]; then
    # The CA goes in as an argument, not through exec stdin (which can
    # arrive cut short), and replaces the file in one rename.
    kc exec cli -- sh -c 'printf "%s\n" "$2" > "$1.tmp" && mv "$1.tmp" "$1"' \
      sh "/tmp/$name-ca.crt" "$(secret_ca "$sec")"
    kc exec cli -- redis-cli --tls --cacert "/tmp/$name-ca.crt" -h "$host" -p "$port" --user default --pass "$pass" --no-auth-warning "$@"
    return
  fi
  kc exec cli -- redis-cli -h "$host" -p "$port" --user default --pass "$pass" --no-auth-warning "$@"
}

# member_pods <instance>: the number of KiviDB pods of the instance.
member_pods() {
  kc get pods -l "kividb.io/cluster=$1,app.kubernetes.io/name=kividb" --no-headers 2>/dev/null | wc -l | tr -d ' '
}

# pod_lines <instance>: one line per KiviDB pod: "<image> <ready...>".
pod_lines() {
  kc get pods -l "kividb.io/cluster=$1,app.kubernetes.io/name=kividb" \
    -o jsonpath='{range .items[*]}{.spec.containers[0].image} {.status.containerStatuses[*].ready}{"\n"}{end}' 2>/dev/null
}

# pods_ready <instance> <n> [image]: exactly n KiviDB pods, all containers
# ready, all running image (a substring) when given.
pods_ready() {
  local lines total good
  lines=$(pod_lines "$1")
  total=$(printf '%s\n' "$lines" | grep -c . || true)
  good=$(printf '%s\n' "$lines" | grep -v false | grep -c -- "${3:-}" || true)
  [ "$total" = "$2" ] && [ "$good" = "$2" ]
}

# pods_can_back_up <instance> <n>: exactly n KiviDB pods, all containers ready,
# each started with the backup storage's settings. Turning backups on rolls the
# pods; the Instance can still read Ready before the rollout has begun.
pods_can_back_up() {
  local lines total good
  lines=$(kc get pods -l "kividb.io/cluster=$1,app.kubernetes.io/name=kividb" \
    -o jsonpath='{range .items[*]}{.spec.containers[*].env[?(@.name=="S3_BUCKET")].name} {.status.containerStatuses[*].ready}{"\n"}{end}')
  total=$(printf '%s\n' "$lines" | grep -c . || true)
  good=$(printf '%s\n' "$lines" | grep -v false | grep -c '^S3_BUCKET .*true' || true)
  [ "$total" = "$2" ] && [ "$good" = "$2" ]
}

# replica_has <instance> <key> <value>: the replicas Service serves the value.
replica_has() {
  local sec host pass
  sec=$(conn_secret "$1")
  host=$(secret_value "$sec" replicasHost)
  pass=$(secret_value "$sec" password)
  [ "$(kc exec cli -- redis-cli -h "$host" -p 6380 --user default --pass "$pass" --no-auth-warning GET "$2")" = "$3" ]
}

# connected_replicas <instance> <n>: the master reports n connected replicas.
connected_replicas() {
  rcli "$1" INFO replication | tr -d '\r' | grep -qx "connected_slaves:$2"
}

# cluster_field_is <instance> <jsonpath field> <value>: a KividbCluster field.
cluster_field_is() {
  [ "$(kc get kividbcluster "$1" -o jsonpath="{$2}")" = "$3" ]
}

# field_is <kind> <name> <jsonpath field> <value>: a field of any object.
field_is() {
  [ "$(kc get "$1" "$2" -o jsonpath="{$3}")" = "$4" ]
}

# cluster_image_is <instance> <image>
cluster_image_is() {
  cluster_field_is "$1" .spec.image "$2"
}

# absent <kind> <name>
absent() {
  ! kc get "$1" "$2" >/dev/null 2>&1
}

# no_member_pods <instance>
no_member_pods() {
  [ "$(kc get pods -l "kividb.io/cluster=$1" --no-headers 2>/dev/null | wc -l | tr -d ' ')" = 0 ]
}

# volumes <instance>: the names of the instance's PersistentVolumeClaims.
volumes() {
  kc get pvc -l "kividb.io/cluster=$1" -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | sort | tr '\n' ' ' | sed 's/ $//'
}

# delete_instance <instance>: deletes it and waits until it is gone, with
# its KividbCluster and pods.
delete_instance() {
  local name=$1
  kc delete instance "$name" --wait=true --timeout=600s
  wait_until 300 "KividbCluster $name gone" absent kividbcluster "$name"
  wait_until 300 "pods of $name gone" no_member_pods "$name"
}

# backup_field <Backup> <jsonpath>: a field of an OpenEverest Backup.
backup_field() {
  kc get backups.backup.openeverest.io "$1" -o jsonpath="{$2}"
}

# restore_field <Restore> <jsonpath>: a field of an OpenEverest Restore.
restore_field() {
  kc get restores.backup.openeverest.io "$1" -o jsonpath="{$2}"
}

# backup_state_is <Backup> <state>
backup_state_is() {
  [ "$(backup_field "$1" .status.state)" = "$2" ]
}

# restore_state_is <Restore> <state>
restore_state_is() {
  [ "$(restore_field "$1" .status.state)" = "$2" ]
}

# wait_backup <Backup> [seconds]: waits for Succeeded; fails at once on
# Failed or Error.
wait_backup() {
  local name=$1 timeout=${2:-600} start state
  start=$(date +%s)
  while :; do
    state=$(backup_field "$name" .status.state)
    case "$state" in
      Succeeded) log "ok: Backup $name Succeeded"; return 0 ;;
      Failed|Error) kc get backups.backup.openeverest.io "$name" -o yaml; fail "Backup $name $state" ;;
    esac
    if [ $(($(date +%s) - start)) -gt "$timeout" ]; then
      kc get backups.backup.openeverest.io "$name" -o yaml || true
      kc get kividbsnapshot,job -o wide || true
      fail "Backup $name not Succeeded after ${timeout}s (state '$state')"
    fi
    sleep 5
  done
}

# s3_keys <prefix>: the object keys under the prefix in the backups bucket,
# one per line, listed through the s3cli pod.
s3_keys() {
  kc exec s3cli -- curl -sS --fail --aws-sigv4 "aws:amz:us-east-1:s3" -u seaweedfsadmin:seaweedfsadmin \
    "http://seaweedfs.seaweedfs.svc.cluster.local/backups?list-type=2&prefix=$1" |
    grep -o '<Key>[^<]*</Key>' | sed -e 's/<Key>//' -e 's#</Key>##'
}

# s3_count_is <prefix> <n>: exactly n objects under the prefix.
s3_count_is() {
  [ "$(s3_keys "$1" | grep -c . || true)" = "$2" ]
}

# refused <file> <extended regexp>: applying the file must fail with a
# message matching the regexp, and create nothing.
refused() {
  local out name
  if out=$(kc apply -f "$1" 2>&1); then
    fail "$1 was accepted: $out"
  fi
  expect_match "$out" "$2" "refusal of $1"
  name=$(sed -n 's/^  name: //p' "$1" | head -1)
  absent instance "$name" || fail "refused Instance $name exists"
}

# patch_refused <instance> <merge patch> <extended regexp>: the update must
# fail with a message matching the regexp.
patch_refused() {
  local out
  if out=$(kc patch instance "$1" --type merge -p "$2" 2>&1); then
    fail "patch $2 of $1 was accepted: $out"
  fi
  expect_match "$out" "$3" "refusal of patch $2"
}

# pods_updated <instance>: every pod of the StatefulSet is at its update
# revision (the operator replaces pods itself, so rollout status does not
# apply).
pods_updated() {
  local rev revs
  rev=$(kc get statefulset "$1" -o jsonpath='{.status.updateRevision}')
  revs=$(kc get pods -l "kividb.io/cluster=$1,statefulset.kubernetes.io/pod-name" \
    -o jsonpath='{range .items[*]}{.metadata.labels.controller-revision-hash}{"\n"}{end}' | sort -u)
  [ -n "$rev" ] && [ "$revs" = "$rev" ]
}

# secret_key_is <secret> <key> <value>: a key of a Secret, decoded ("" when
# the key is absent).
secret_key_is() {
  [ "$(kc get secret "$1" -o jsonpath="{.data.$2}" | base64 -d)" = "$3" ]
}

# cond_is <instance> <condition type> <status>: an Instance condition's status.
cond_is() {
  [ "$(cond "$1" "$2")" = "$3" ]
}

# cond_message <instance> <condition type>: an Instance condition's message.
cond_message() {
  kc get instance "$1" -o jsonpath="{.status.conditions[?(@.type==\"$2\")].message}"
}

# config_is <instance> <setting> <value>: CONFIG GET on the master answers
# the value.
config_is() {
  [ "$(rcli "$1" CONFIG GET "$2" 2>/dev/null | tail -1)" = "$3" ]
}
