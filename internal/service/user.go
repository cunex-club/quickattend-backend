package service

import (
	"context"
	"errors"
	"strconv"

	dtoRes "github.com/cunex-club/quickattend-backend/internal/dto/response"
	"github.com/cunex-club/quickattend-backend/internal/infrastructure/http/response"
	"gorm.io/gorm"
)

type UserService interface {
	GetUserByRefId(callerID string, refIdStr string, ctx context.Context) (*dtoRes.GetUserByRefIdRes, *response.APIError)
}

func errViewOtherUser() *response.APIError {
	return &response.APIError{
		Code:    response.ErrForbidden,
		Status:  403,
		Message: "You can only view your own profile",
	}
}

func (s *service) GetUserByRefId(callerID string, refIdStr string, ctx context.Context) (*dtoRes.GetUserByRefIdRes, *response.APIError) {
	refId, err := strconv.ParseUint(refIdStr, 10, 64)
	if err != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: "Invalid format of path parameter 'ref_id'",
		}
	}

	user, err := s.repo.Auth.GetUserByRefId(refId, ctx)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errViewOtherUser()
		}

		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Status:  500,
			Message: "Internal DB error",
		}
	}

	if !isOwnProfile(callerID, user.ID.String()) {
		return nil, errViewOtherUser()
	}

	return &dtoRes.GetUserByRefIdRes{
		RefID:         s.FormatRefIdToStr(user.RefID),
		UserType:      string(user.UserType),
		FirstnameTH:   user.FirstnameTH,
		SurnameTH:     user.SurnameTH,
		TitleTH:       user.TitleTH,
		FacultyNameTH: user.FacultyNameTH,
		FirstnameEN:   user.FirstnameEN,
		SurnameEN:     user.SurnameEN,
		TitleEN:       user.TitleEN,
		FacultyNameEN: user.FacultyNameEN,
	}, nil
}

func isOwnProfile(callerID string, targetID string) bool {
	return callerID != "" && callerID == targetID
}
