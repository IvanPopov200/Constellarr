#!/usr/bin/env bash
set -eu
umask 077
cd "$(dirname "$0")"
suite=$PWD
read -r -a docker_cmd <<< "${DOCKER:-docker}"
if [[ -z ${DOCKER:-} ]] && ! docker info >/dev/null 2>&1 && sudo -n docker info >/dev/null 2>&1; then
  docker_cmd=(sudo -n docker)
fi
"${docker_cmd[@]}" info >/dev/null
npm ci --no-audit --no-fund
./node_modules/.bin/playwright install chromium --only-shell

run=$(mktemp -d "${TMPDIR:-/tmp}/constellarr-e2e.XXXXXXXX")
project=$(basename "$run" | tr '[:upper:].' '[:lower:]-')
compose=
finish() {
  result=$?
  trap - EXIT
  if [[ -n $compose ]]; then
    "$compose" logs --no-color > "$(dirname "$compose")/compose.log" 2>&1 || true
    if [[ $result != 0 && ${E2E_KEEP:-0} == 1 ]]; then
      echo "Keeping the failed installation. Inspect with: $compose logs"
      echo "Stop and remove its containers with: $compose down --rmi local"
    else
      "$compose" down --rmi local || result=1
    fi
  fi
  if [[ $result == 0 ]]; then rm -rf "$run"; else echo "Failure artifacts: $run"; fi
  exit "$result"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
for scenario in fresh import; do
  dir="$run/$scenario"
  mkdir -p "$dir"/{config,data,fixtures}
  compose="$dir/compose"
  printf "E2E_DIR='%s'\nE2E_UID=%s\nE2E_GID=%s\n" "$dir" "$(id -u)" "$(id -g)" > "$dir/compose.env"
  if [[ $scenario == import ]]; then
    echo "E2E_METADATA_URL=http://127.0.0.1:41900/omdb/" >> "$dir/compose.env"
  fi
  extra_compose=()
  if [[ -n ${E2E_APP_IMAGE:-} || -n ${E2E_FIXTURE_IMAGE:-} ]]; then
    {
      echo "services:"
      if [[ -n ${E2E_APP_IMAGE:-} ]]; then printf "  app:\n    image: %s\n" "$E2E_APP_IMAGE"; fi
      if [[ -n ${E2E_FIXTURE_IMAGE:-} ]]; then printf "  fixture:\n    image: %s\n" "$E2E_FIXTURE_IMAGE"; fi
    } > "$dir/images.yaml"
    extra_compose=(-f "$dir/images.yaml")
  fi
  {
    echo '#!/usr/bin/env bash'
    echo 'unset E2E_DIR E2E_UID E2E_GID E2E_METADATA_URL'
    printf 'exec %q ' "${docker_cmd[0]}"
    printf '%q ' "${docker_cmd[@]:1}" compose --env-file "$dir/compose.env" -p "$project" -f "$suite/compose.yaml" "${extra_compose[@]}"
    printf '"$@"\n'
  } > "$compose"
  chmod 700 "$compose"
  if [[ $scenario == fresh ]]; then
    build_services=()
    if [[ -z ${E2E_APP_IMAGE:-} ]]; then build_services+=(app); fi
    if [[ -z ${E2E_FIXTURE_IMAGE:-} ]]; then build_services+=(fixture); fi
    if (( ${#build_services[@]} > 0 )); then "$compose" build "${build_services[@]}"; fi
  fi
  "$compose" up -d --wait --wait-timeout 90
  url="http://$("$compose" port fixture 8080)"
  echo "$scenario installation: $url ($dir)"
  node browser.mjs "$scenario" "$url" "$dir" setup
  "$compose" restart app
  "$compose" up -d --wait --wait-timeout 90
  node browser.mjs "$scenario" "$url" "$dir" restart
  if [[ $scenario == fresh ]]; then "$compose" down; fi
done
echo "Both onboarding paths, transfers, imports and restarts passed."
