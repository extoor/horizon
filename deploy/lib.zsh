# Shared by the set-*.sh scripts: ask for a secret (hidden input), check its form, store it in deploy/local/ (mode 600).
set -eu
umask 077
dir="${HORIZON_LOCAL:-${0:A:h}/local}"
mkdir -p "$dir"

# ask <file> <question> <regex> <what it should be> [<other file that must differ>]
ask() {
  local value
  while true; do
    read -rs "value?$2 и нажми Enter (пусто = пропустить): " || value=''
    echo
    value="${value//[[:space:]]/}"
    if [[ -z "$value" ]]; then
      echo "  пропущено"; return
    elif [[ ! "$value" =~ $3 ]]; then
      echo "  это не похоже на $4 (длина ${#value}), попробуй ещё раз"
    elif [[ -n "${5:-}" && -f "$dir/$5" && "$(<"$dir/$5")" == "$value" ]]; then
      echo "  то же самое уже записано для другого канала, скопируй другой"
    else
      printf '%s' "$value" > "$dir/$1"
      chmod 600 "$dir/$1"
      echo "  сохранено, длина ${#value}"; return
    fi
  done
}
