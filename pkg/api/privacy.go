package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"

	"github.com/rh-ai-community-plugins/gpu-booking/pkg/database"
	"github.com/rh-ai-community-plugins/gpu-booking/pkg/kube"
)

// Shown in place of hidden names.
const (
	hiddenUser      = "Hidden user"
	hiddenNamespace = "Hidden namespace"
)

// rowIDKey keys the opaque IDs of sync rows whose ID holds a hidden
// namespace. Random per process: a plain hash of a guessable name could be
// brute-forced.
var rowIDKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return key
}()

// readPrivacy returns the privacy toggles. When they cannot be read,
// everything is hidden.
func readPrivacy(ctx context.Context) database.Privacy {
	p, err := database.GetPrivacy(ctx)
	if err != nil {
		slog.Error("reading privacy settings failed, hiding everything", "error", err)
		return database.Privacy{HideNamespaces: true, HideUsers: true, HideDescriptions: true}
	}
	return p
}

// redactor hides from one viewer the names the privacy toggles cover. The
// viewer's own rows are left untouched. The zero value hides nothing.
type redactor struct {
	database.Privacy
	user, ns string // the viewer and their own namespace
}

func newRedactor(ctx context.Context, user *UserInfo) redactor {
	if user.IsAdmin {
		return redactor{}
	}
	return redactor{readPrivacy(ctx), user.Username, kube.UserNamespace(user.Username)}
}

// hidesNamespace reports whether a namespace is hidden: any of them, or with
// users hidden the personal ones, which name their user. An unknown
// namespace ("") counts as personal. The viewer's own namespace is never
// hidden from them.
func (r redactor) hidesNamespace(ns string) bool {
	if ns != "" && ns == r.ns {
		return false
	}
	return r.HideNamespaces || r.HideUsers && (ns == "" || kube.IsUserNamespace(ns))
}

// hidesUser reports whether a username is hidden. A service account's name
// also holds its namespace.
func (r redactor) hidesUser(name string) bool {
	return r.HideUsers || r.HideNamespaces && strings.HasPrefix(name, "system:serviceaccount:")
}

// hidesOwner reports whether a booking owner is hidden: a namespace or a user.
func (r redactor) hidesOwner(name string, isNamespace bool) bool {
	if isNamespace {
		return r.hidesNamespace(name)
	}
	return r.hidesUser(name)
}

func (r redactor) owner(name string, isNamespace bool) string {
	switch {
	case !r.hidesOwner(name, isNamespace):
		return name
	case isNamespace:
		return hiddenNamespace
	}
	return hiddenUser
}

func isSyncRow(b database.Booking) bool {
	return b.Source == database.SourceConsumed || b.Source == database.SourceExternal
}

// ownRow reports whether the row is the viewer's own.
func (r redactor) ownRow(b database.Booking) bool {
	if r.user == "" {
		return false
	}
	if isSyncRow(b) {
		return b.User == r.user || r.ns != "" && kube.SyncBookingNamespace(b.ID) == r.ns
	}
	return b.Email == r.user || b.User == r.user && b.BookingType != database.BookingTypeSystem
}

// hidesRowID reports whether the row's ID holds a hidden namespace.
func (r redactor) hidesRowID(b database.Booking) bool {
	return isSyncRow(b) && !r.ownRow(b) && r.hidesNamespace(kube.SyncBookingNamespace(b.ID))
}

// booking returns the booking as the viewer may see it.
func (r redactor) booking(b database.Booking) database.Booking {
	if r.ownRow(b) {
		return b
	}
	if isSyncRow(b) {
		ns := kube.SyncBookingNamespace(b.ID)
		ownerIsNamespace := ns == "" || b.User == ns
		// The description of a sync row is its namespace, or empty.
		if r.hidesNamespace(b.Description) {
			b.Description = ""
		}
		if r.hidesRowID(b) {
			mac := hmac.New(sha256.New, rowIDKey)
			mac.Write([]byte(b.ID))
			b.ID = "hidden-" + hex.EncodeToString(mac.Sum(nil))
			b.Description = ""
		}
		b.User = r.owner(b.User, ownerIsNamespace)
	} else {
		b.User = r.owner(b.User, b.BookingType == database.BookingTypeSystem)
		if r.HideDescriptions {
			b.Description = ""
		}
	}
	if r.hidesUser(b.Email) {
		b.Email = ""
	}
	return b
}

// workload returns the preempted workload as the viewer may see it. Its name
// and message are free text that can hold a user or a namespace; the message
// of the viewer's own workload can name the ClusterQueue that preempted it.
func (r redactor) workload(w kube.PreemptedWorkload) kube.PreemptedWorkload {
	if r.HideNamespaces || r.HideUsers {
		w.Message = ""
	}
	if r.user != "" && (w.Owner == r.user || w.Namespace == r.ns) {
		return w
	}
	hideNS := r.hidesNamespace(w.Namespace)
	if r.HideUsers || hideNS {
		w.Name = ""
	}
	w.Owner = r.owner(w.Owner, w.Owner == w.Namespace)
	if hideNS {
		w.Namespace = hiddenNamespace
	}
	return w
}
