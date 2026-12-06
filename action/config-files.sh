# In-repo config file names. internal/config/load_test.go checks this list
# against configFileNames.
config_file_names=(
  skiptrace.yaml
  skiptrace.yml
  skiptrace.json
  .skiptrace.yaml
  .skiptrace.yml
  .skiptrace.json
  .skiptrace/config.yaml
  .skiptrace/config.yml
  .skiptrace/config.json
)

# Print config files that exist under $1, one absolute path per line.
config_files_found() {
  local repo=$1 name
  for name in "${config_file_names[@]}"; do
    if [[ -f "$repo/$name" ]]; then
      printf '%s\n' "$repo/$name"
    fi
  done
}

# True when the file is YAML. .json is JSON. Anything else is JSON when the
# first non-space character is { or [, matching the CLI.
config_is_yaml() {
  local file=$1 base first
  base=$(basename "$file")
  case "$base" in
    *.yaml|*.yml|*.YAML|*.YML) return 0 ;;
    *.json|*.JSON) return 1 ;;
  esac
  first=$(tr -d '[:space:]' < "$file" | head -c 1 || true)
  case "$first" in
    "{"|"[") return 1 ;;
  esac
  return 0
}

# Print the file as one JSON document. JSON is copied through. YAML is converted.
config_as_json() {
  local file=$1 here
  if ! config_is_yaml "$file"; then
    cat "$file"
    return
  fi
  if ! command -v python3 >/dev/null 2>&1; then
    echo "skiptrace: python3 is required to read a YAML config" >&2
    return 1
  fi
  here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
  python3 "$here/yaml_to_json.py" "$file"
}
