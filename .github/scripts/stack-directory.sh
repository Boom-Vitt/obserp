# The private pgTAP stack records a physical path and the directory it created there.
physical_directory() (
  CDPATH='' cd -P -- "$1" && pwd -P
)

stack_directory_id() {
  [ "$(physical_directory "$1" 2>/dev/null)" = "$1" ] || return 1
  stat -c '%d:%i' -- "$1" 2>/dev/null || stat -f '%d:%i' -- "$1"
}

# The caller checks the physical parent first. A missing child is safe; a dangling link is not.
plain_stack_child() {
  [ ! -L "$1" ] && { [ ! -e "$1" ] || [ -d "$1" ]; }
}

stack_child_id() {
  plain_stack_child "$1" || return 1
  if [ -d "$1" ]; then
    stack_directory_id "$1"
  fi
}
