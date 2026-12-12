package prospect

import "errors"

var (
	ErrInvalidEmail               = errors.New("invalid email")
	ErrEmailActivityAlreadyExists = errors.New("email and activity combination already exists")
	ErrNotExist                   = errors.New("prospect does not exist")
	ErrInvalidUUID                = errors.New("invalid syntax of uuid")
	ErrRepositoryBadInput         = errors.New("invalid repository input")
	ErrRecentProspectExists       = errors.New("a prospect with this email and activity was created recently")
)
