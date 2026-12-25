// Package diskspace reports how much space a filesystem has left, so jobs
// that write large files (backups, plugin runs) can stop before the disk the
// database and the CMS share fills up.
package diskspace
