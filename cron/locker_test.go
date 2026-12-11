package cron

import (
	"testing"

	testify "github.com/stretchr/testify/assert"
)

func TestLocalLocker(t *testing.T) {
	l := newLocalLocker()
	release, acquired, err := l.TryLock("resource", 1)
	testify.NoError(t, err)
	testify.True(t, acquired)
	testify.NotNil(t, release)

	_, acquired, err = l.TryLock("resource", 1)
	testify.NoError(t, err)
	testify.False(t, acquired)

	otherRelease, acquired, err := l.TryLock("other-resource", 1)
	testify.NoError(t, err)
	testify.True(t, acquired)
	testify.NoError(t, otherRelease.Release())

	testify.NoError(t, release.Release())
	testify.NoError(t, release.Release())
	release, acquired, err = l.TryLock("resource", 1)
	testify.NoError(t, err)
	testify.True(t, acquired)
	testify.NoError(t, release.Release())

}
