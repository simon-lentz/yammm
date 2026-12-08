// Package twin shares its name with another package of the module, so a link
// that qualifies a name with it resolves by the self-name rule alone: [twin.Present]
// names a declaration here and [twin.Absent] names none.
package twin

// Present is here so the self-qualified link has a target.
const Present = 1
