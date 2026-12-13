package watch

import "golang.org/x/sys/unix"

// File systems whose changes made elsewhere send no inotify events: the
// network shares a music folder is usually mounted from, and FUSE (sshfs,
// rclone), whose changes only show when the folder is read.
var remoteFS = map[int64]bool{
	unix.NFS_SUPER_MAGIC:  true,
	unix.SMB_SUPER_MAGIC:  true,
	unix.SMB2_SUPER_MAGIC: true,
	unix.CIFS_SUPER_MAGIC: true,
	unix.FUSE_SUPER_MAGIC: true,
	0x01021997:            true, // v9fs, Docker Desktop's and WSL's shares
}

func isRemote(path string) bool {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return false
	}
	return remoteFS[int64(st.Type)]
}
