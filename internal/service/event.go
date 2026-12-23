package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	dtoReq "github.com/cunex-club/quickattend-backend/internal/dto/request"
	dtoRes "github.com/cunex-club/quickattend-backend/internal/dto/response"
	"github.com/cunex-club/quickattend-backend/internal/entity"
	"github.com/cunex-club/quickattend-backend/internal/infrastructure/http/response"
	"github.com/cunex-club/quickattend-backend/internal/repository"
)

var thaiLoc = time.FixedZone(entity.ThaiTZ, 7*3600)

type EventService interface {
	DeleteById(eventIDStr string, userIDStr string, ctx context.Context) *response.APIError
	DuplicateById(Req dtoReq.DuplicateEventReq, EventID string, userIDStr string, ctx context.Context) (*dtoRes.DuplicateEventRes, *response.APIError)
	Comment(checkInReq dtoReq.CommentReq, userIdStr string, ctx context.Context) *response.APIError
	PostParticipantService(code string, eventId string, userId string, scannedLocX float64, scannedLocY float64, ctx context.Context) (*dtoRes.PostParticipantRes, *response.APIError)

	GetOneEventService(eventIdStr string, userIdStr string, ctx context.Context) (res *dtoRes.GetOneEventRes, err *response.APIError)

	CreateEvent(ctx context.Context, req dtoReq.CreateEventReq, userId string) (*dtoRes.CreateEventRes, error)
	UpdateEvent(ctx context.Context, id string, userId string, updates dtoReq.UpdateEventReq) (*dtoRes.UpdateEventRes, error)

	GetEventsValidateArgs(userIDStr string, queryParams map[string]string, ctx context.Context) (validated *GetEventsValidateArgsReturn, err *response.APIError)
	GetMyEventsService(userID datatypes.UUID, search string, ctx context.Context) (res *[]dtoRes.GetEventsRes, err *response.APIError)
	GetDiscoveryEventsService(args *GetEventsWithPaginationArgs) (res *[]dtoRes.GetDiscoveryEventsRes, pagination *response.Pagination, err *response.APIError)
	GetPastEventsService(args *GetEventsWithPaginationArgs) (res *[]dtoRes.GetEventsRes, pagination *response.Pagination, err *response.APIError)
	ExportEventParticipants(ctx context.Context, eventID string, userID string) (filename string, content []byte, err *response.APIError)
	GetRecentParticipants(ctx context.Context, eventID string, userID string) (data []dtoRes.RecentParticipantRes, err *response.APIError)
}

type GetEventsValidateArgsReturn struct {
	UserID   datatypes.UUID
	MyEvents GetEventsMode
	Page     int
	PageSize int
	Search   string
	Roles              []string
	RoleFilterProvided bool
	Date               *time.Time
	Sort               string
}

type GetEventsWithPaginationArgs struct {
	UserID             datatypes.UUID
	Page               int
	PageSize           int
	Search             string
	Roles              []string
	RoleFilterProvided bool
	Date               *time.Time
	Sort               string
	Ctx                context.Context
}

type GetEventsMode int

const (
	MyEvents GetEventsMode = iota
	PastEvents
	Discovery
)

func (s *service) Comment(commentReq dtoReq.CommentReq, userIdStr string, ctx context.Context) *response.APIError {
	userIdUUID, err := uuid.Parse(userIdStr)
	if err != nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "invalid user_id from JWT claim",
			Status:  400,
		}
	}

	decoded, err := base64.StdEncoding.DecodeString(commentReq.EncodedOneTimeCode)
	if err != nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "failed to interpret one_time_code as base64 encoded",
			Status:  400,
		}
	}

	raw := string(decoded)
	idx := strings.LastIndex(raw, ".")
	if idx == -1 {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "invalid one_time_code format",
			Status:  400,
		}
	}

	strTimeStamp := raw[:idx]
	strCheckInRowId := raw[idx+1:]

	checkInRowId, err := uuid.Parse(strCheckInRowId)
	if err != nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "failed to parse check-in target id",
			Status:  400,
		}
	}

	timeStamp, err := time.Parse(time.RFC3339, strTimeStamp)
	if err != nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "failed to parse timeStamp to go time",
			Status:  400,
		}
	}

	s.logger.Info().
		Str("timeStamp", timeStamp.String()).
		Str("checkInRowId", checkInRowId.String()).
		Msg("Received timeStamp and target row-id to check-in Event-Participant")

	eventID, err := s.repo.Event.GetEventIDForCheckInRow(checkInRowId, ctx)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &response.APIError{
				Code:    response.ErrBadRequest,
				Message: entity.ErrCheckInTargetNotFound.Error(),
				Status:  400,
			}
		}
		return &response.APIError{
			Code:    response.ErrInternalError,
			Message: "internal db error",
			Status:  500,
		}
	}

	role, roleErr := s.repo.Event.GetUserRoleInEvent(eventID, userIdUUID, ctx)
	if roleErr != nil && !errors.Is(roleErr, gorm.ErrRecordNotFound) {
		return &response.APIError{
			Code:    response.ErrInternalError,
			Message: "internal db error",
			Status:  500,
		}
	}
	if role == nil {
		return &response.APIError{
			Code:    response.ErrForbidden,
			Message: "user is not staff, manager, or owner of this event",
			Status:  403,
		}
	}

	if err := s.repo.Event.Comment(
		checkInRowId,
		timeStamp,
		commentReq.Comment,
		ctx,
	); err != nil {

		if errors.Is(err, entity.ErrAlreadyCommented) {
			return &response.APIError{
				Code:    response.ErrConflict,
				Message: err.Error(),
				Status:  409,
			}
		}

		if errors.Is(err, entity.ErrCheckInTargetNotFound) {
			return &response.APIError{
				Code:    response.ErrBadRequest,
				Message: err.Error(),
				Status:  400,
			}
		}

		return &response.APIError{
			Code:    response.ErrInternalError,
			Message: "internal db error",
			Status:  500,
		}
	}

	return nil
}

func (s *service) DeleteById(eventIDStr string, userIDStr string, ctx context.Context) *response.APIError {
	eventID, parseErr := uuid.Parse(eventIDStr)
	if parseErr != nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "invalid event_id format",
			Status:  400,
		}
	}

	if _, err := uuid.Parse(userIDStr); err != nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "invalid user_id format",
			Status:  400,
		}
	}

	if eventID == uuid.Nil {
		return &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "nil event_id not allowed",
			Status:  400,
		}
	}

	err := s.repo.Event.DeleteById(eventID, userIDStr, ctx)

	if err != nil {
		logger := s.logger.Error().
			Err(err).
			Str("event_id", eventIDStr).
			Str("user_id", userIDStr).
			Str("action", "delete_event")

		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Msg("event not found")
			return &response.APIError{
				Code:    response.ErrNotFound,
				Message: "event not found",
				Status:  404,
			}
		}

		if errors.Is(err, entity.ErrInsufficientPermissions) {
			logger.Msg("user unauthorized")
			return &response.APIError{
				Code:    response.ErrForbidden,
				Message: "insufficient permissions",
				Status:  403,
			}
		}

		if errors.Is(err, entity.ErrNilUUID) {
			logger.Msg("attempt deleting nil uuid")
			return &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "nil uuid not allowed",
				Status:  400,
			}
		}

		logger.Msg("service failed to delete event")
		return &response.APIError{
			Code:    response.ErrInternalError,
			Message: "internal db error",
			Status:  500,
		}
	}

	return nil
}

func (s *service) DuplicateById(Req dtoReq.DuplicateEventReq, eventIDStr string, userIDStr string, ctx context.Context) (*dtoRes.DuplicateEventRes, *response.APIError) {
	eventID, parseErr := uuid.Parse(eventIDStr)
	if parseErr != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "invalid event_id format",
			Status:  400,
		}
	}

	if _, err := uuid.Parse(userIDStr); err != nil {
		return nil, &response.APIError{
			Code:    response.ErrUnauthorized,
			Message: "invalid user_id format",
			Status:  401,
		}
	}

	isOwner, authErr := s.repo.Event.IsUserEventOwner(eventID, userIDStr, ctx)
	if authErr != nil {
		s.logger.Error().
			Err(authErr).
			Str("event_id", eventIDStr).
			Str("user_id", userIDStr).
			Str("action", "duplicate_event_auth").
			Msg("failed to check event permissions")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "internal db error",
			Status:  500,
		}
	}

	if !isOwner {
		return nil, &response.APIError{
			Code:    response.ErrForbidden,
			Message: "insufficient permissions",
			Status:  403,
		}
	}

	originalEvent, findErr := s.repo.Event.FindById(eventID, ctx)
	if findErr != nil {
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			return nil, &response.APIError{
				Code:    response.ErrNotFound,
				Message: "event not found",
				Status:  404,
			}
		}
		s.logger.Error().
			Err(findErr).
			Str("event_id", eventIDStr).
			Str("action", "duplicate_event_find").
			Msg("failed to find event for duplication")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "internal db error",
			Status:  500,
		}
	}

	// validate payload
	// timezone
	if err := validateThaiTimezone(Req.Timezone); err != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: err.Error(),
		}
	}

	// start_time, end_time
	startTime, err := parseTime(Req.StartTime)
	if err != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: err.Error(),
		}
	}
	endTime, err := parseTime(Req.EndTime)
	if err != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: err.Error(),
		}
	}
	if !endTime.After(startTime) {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: "end_time must be after start_time",
		}
	}
	if !isSameDay(startTime, endTime) {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: fmt.Sprintf("start_time and end_time must be on the same day in timezone %s", entity.ThaiTZ),
		}
	}

	// agenda
	agendas, err := buildAgendas(Req.Agenda, startTime, endTime)
	if err != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: err.Error(),
		}
	}

	if err := validateCoordinates(Req.LocationLat, Req.LocationLong); err != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Status:  400,
			Message: err.Error(),
		}
	}
	if Req.EvaluationForm != nil {
		if err := validateEvaluationForm(*Req.EvaluationForm); err != nil {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Status:  400,
				Message: err.Error(),
			}
		}
	}

	// build new event
	newEvent := *originalEvent
	newEvent.ID = datatypes.UUID(uuid.New())

	// break the memory link from originalEvent, insert new information
	// location
	newEvent.Location = Req.Location

	// start_time
	newEvent.StartTime = startTime

	// end_time
	newEvent.EndTime = endTime

	// evaluation_form
	newEvent.EvaluationForm = Req.EvaluationForm

	// location_point
	newEvent.LocationPoint = entity.Point{
		X: Req.LocationLong,
		Y: Req.LocationLat,
	}

	// agenda
	newEvent.EventAgenda = make([]entity.EventAgenda, 0, len(agendas))
	for _, item := range agendas {
		newEvent.EventAgenda = append(newEvent.EventAgenda, entity.EventAgenda{
			ActivityName: item.ActivityName,
			StartTime:    item.StartTime,
			EndTime:      item.EndTime,
		})
	}

	// copy over other existing info
	// Whitelist
	newEvent.EventWhitelist = make([]entity.EventWhitelist, 0, len(originalEvent.EventWhitelist))
	for _, item := range originalEvent.EventWhitelist {
		newEvent.EventWhitelist = append(newEvent.EventWhitelist, entity.EventWhitelist{
			AttendeeRefID: item.AttendeeRefID,
		})
	}
	newEvent.EventWhitelistPending = make([]entity.EventWhitelistPending, 0, len(originalEvent.EventWhitelistPending))
	for _, item := range originalEvent.EventWhitelistPending {
		newEvent.EventWhitelistPending = append(newEvent.EventWhitelistPending, entity.EventWhitelistPending{
			AttendeeRefID: item.AttendeeRefID,
		})
	}

	// Faculties
	newEvent.EventAllowedFaculties = make([]entity.EventAllowedFaculties, 0, len(originalEvent.EventAllowedFaculties))
	for _, item := range originalEvent.EventAllowedFaculties {
		newEvent.EventAllowedFaculties = append(newEvent.EventAllowedFaculties, entity.EventAllowedFaculties{
			FacultyNO: item.FacultyNO,
		})
	}

	// Users
	newEvent.EventUser = make([]entity.EventUser, 0, len(originalEvent.EventUser))
	for _, item := range originalEvent.EventUser {
		newEvent.EventUser = append(newEvent.EventUser, entity.EventUser{
			UserID: item.UserID,
			Role:   item.Role,
		})
	}
	newEvent.EventUserPending = make([]entity.EventUserPending, 0, len(originalEvent.EventUserPending))
	for _, item := range originalEvent.EventUserPending {
		newEvent.EventUserPending = append(newEvent.EventUserPending, entity.EventUserPending{
			UserRefID: item.UserRefID,
			Role:      item.Role,
		})
	}

	createdEvent, createErr := s.repo.Event.Create(&newEvent, ctx)
	if createErr != nil {
		s.logger.Error().
			Err(createErr).
			Str("event_id", eventIDStr).
			Str("action", "duplicate_event").
			Msg("failed to duplicate event")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "failed to duplicate event",
			Status:  500,
		}
	}

	return &dtoRes.DuplicateEventRes{
		DuplicatedEventId: createdEvent.ID.String(),
	}, nil
}

func (s *service) PostParticipantService(code string, eventId string, userId string, scannedLocX float64, scannedLocY float64, ctx context.Context) (*dtoRes.PostParticipantRes, *response.APIError) {
	if code == "" {
		return nil, &response.APIError{
			Code:    "INVALID_QR",
			Message: "Missing URL path parameter 'qrcode'",
			Status:  400,
		}
	}

	eventIdErr := uuid.Validate(eventId)
	if eventIdErr != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "Invalid event ID format",
			Status:  400,
		}
	}
	eventIdUuid := datatypes.UUID(datatypes.BinUUIDFromString(eventId))

	userIdErr := uuid.Validate(userId)
	if userIdErr != nil {
		s.logger.Error().Err(userIdErr).
			Str("user_id", userId)
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "Invalid format of user_id from JWT claim",
			Status:  400,
		}
	}
	userIdUuid := datatypes.UUID(datatypes.BinUUIDFromString(userId))

	// Request for participant profile
	CUNEXGetQRURL := s.cfg.LLEConfig.QRCodeInfoURL
	clientId, clientSecret := s.cfg.LLEConfig.QRCredentials()
	if clientId == "" || clientSecret == "" {
		s.logger.Error().Str("Error", "Missing env config 'LLE_CLIENT_ID'/'LLE_CLIENT_SECRET'")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Missing CU NEX client credentials",
			Status:  500,
		}
	}

	req, formNewReqErr := http.NewRequest(http.MethodGet, CUNEXGetQRURL, nil)
	if formNewReqErr != nil {
		s.logger.Error().Err(formNewReqErr).Str("Error", "Failed to form new HTTP request for CU NEX GET qrcode")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Failed to form HTTP request for CU NEX GET qrcode",
			Status:  500,
		}
	}

	query := req.URL.Query()
	query.Add("qrcode", code)
	req.URL.RawQuery = query.Encode()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("ClientId", clientId)
	req.Header.Set("ClientSecret", clientSecret)

	resp, doErr := s.httpClient.Do(req)
	if doErr != nil {
		s.logger.Error().Err(doErr).Msg("Failed to perform request for CU NEX GET qrcode")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Failed to perform request for CU NEX GET qrcode",
			Status:  500,
		}
	}
	defer resp.Body.Close()

	var CUNEXSuccess entity.CUNEXGetQRSuccessResponse

	switch resp.StatusCode {
	case 200:
		parseErr := json.NewDecoder(resp.Body).Decode(&CUNEXSuccess)
		if parseErr != nil {
			s.logger.Error().Err(parseErr).Str("Error", "Could not parse success response from CU NEX GET qrcode")
			return nil, &response.APIError{
				Code:    response.ErrInternalError,
				Message: "Could not parse success response from CU NEX GET qrcode",
				Status:  500,
			}
		}

	case 401:
		// Incorrect ClientId or ClientSecret
		s.logger.Error().Str("Error", "Authorization error from CU NEX GET qrcode")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Authorization error from CU NEX GET qrcode",
			Status:  500,
		}

	case 204:
		// Per LLE reference: 204 means the qrcode/token could not be resolved
		// for this project (expired, invalid, or issued to a different
		// project) — distinct from an unexpected status code.
		return nil, &response.APIError{
			Code:    "INVALID_QR",
			Message: "qrcode expired or invalid",
			Status:  400,
		}

	case 403:
		// LLE reference: 403 from this endpoint has three distinct causes —
		// (1) the qrcode parameter wasn't sent at all, (2) this ClientId has
		// no scope for qrcodeinfo_for_all, (3) the QR is genuinely
		// expired/used. We always send `code`, so log its presence to help
		// tell (1)/(2) apart from (3) server-side, even though the
		// user-facing message stays the same.
		s.logger.Warn().
			Bool("qrcode_param_sent", strings.TrimSpace(code) != "").
			Str("Error", "403 from CU NEX GET qrcode — check ClientId scope before assuming the QR itself is expired/used").
			Msg("CU NEX GET qrcode rejected the request")
		return nil, &response.APIError{
			Code:    "INVALID_QR",
			Message: "qrcode expired or invalid",
			Status:  400,
		}

	case 500:
		s.logger.Error().Str("Error", "Internal server error from CU NEX GET qrcode")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal error from CU NEX GET qrcode",
			Status:  500,
		}

	default:
		s.logger.Error().Str("Error", fmt.Sprintf("Response with unexpected status code from CU NEX GET qrcode: %d", resp.StatusCode))
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Response with unknown status code from CU NEX GET qrcode",
			Status:  500,
		}

	}

	// Format participant info from CU NEX API to fit our uses
	if CUNEXSuccess.RefId == nil || strings.TrimSpace(*CUNEXSuccess.RefId) == "" {
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Missing refID from CU NEX GET qrcode",
			Status:  502,
		}
	}
	refIdUInt, convertErr := strconv.ParseUint(*CUNEXSuccess.RefId, 10, 64)
	if convertErr != nil {
		s.logger.Error().Err(convertErr).Str("Error", "Invalid refID returned from CU NEX GET qrcode")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Invalid refID returned from CU NEX GET qrcode",
			Status:  500,
		}
	}

	orgCode, nonNumericFacultyCode := parseFacultyOrgCode(CUNEXSuccess.FacultyCode)
	if nonNumericFacultyCode != "" {
		s.logger.Warn().Str("faculty_code", nonNumericFacultyCode).
			Msg("non-numeric facultyCode from CU NEX; treated as no faculty match")
	}

	// Insert participant now to allow inserting them into EventParticipants later
	var (
		orgTH *string
		orgEN *string
	)
	userType, validUserType := entity.ParseUserType(string(CUNEXSuccess.UserType))
	if !validUserType {
		s.logger.Error().Str("Error", fmt.Sprintf("Invalid userType returned from CU NEX GET qrcode: %s", CUNEXSuccess.UserType))
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Invalid userType returned from CU NEX GET qrcode",
			Status:  500,
		}
	}

	switch userType {
	case entity.STUDENTS:
		orgTH = CUNEXSuccess.FacultyNameTH
		orgEN = CUNEXSuccess.FacultyNameEN

	case entity.STAFFS:
		orgTH = firstNonBlank(CUNEXSuccess.DepartmentNameTH, CUNEXSuccess.FacultyNameTH)
		orgEN = firstNonBlank(CUNEXSuccess.DepartmentNameEN, CUNEXSuccess.FacultyNameEN)
	}

	userToUpsert := entity.User{
		RefID:         refIdUInt,
		UserType:      userType,
		FirstnameTH:   CUNEXSuccess.FirstNameTH,
		SurnameTH:     CUNEXSuccess.LastNameTH,
		FirstnameEN:   CUNEXSuccess.FirstNameEN,
		SurnameEN:     CUNEXSuccess.LastNameEN,
		FacultyNameTH: orgTH,
		FacultyNameEN: orgEN,
	}
	notToUpdate := []string{"title_th", "title_en"}
	user, upsertErr := s.repo.Auth.UpsertUserByRefId(&userToUpsert, &notToUpdate, ctx)
	if upsertErr != nil {
		s.logger.Error().Err(upsertErr).
			Uint64("participant_ref_id", refIdUInt).
			Str("action", "upsert_user_by_ref_id").
			Msg("failed to upsert user by ref id")

		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error",
			Status:  500,
		}
	}

	// Sync event user and whitelist pending
	if err := s.repo.Auth.SyncWhitelistPendingToWhitelist(ctx, user.RefID); err != nil {
		s.logger.Error().
			Err(err).
			Uint64("user_ref_id", user.RefID).
			Str("action", "sync_whitelist_pending").
			Msg("failed to sync whitelist pending to whitelist")
	}

	if err := s.repo.Auth.SyncEventUserPendingToEventUser(ctx, user.ID, user.RefID); err != nil {
		s.logger.Error().
			Err(err).
			Uint64("user_ref_id", user.RefID).
			Str("action", "sync_event_user_pending").
			Msg("failed to sync event user pending to event user")
	}

	// Get event info for checking scanning/check in permission
	event, getEventErr := s.repo.Event.GetEventForCheckin(ctx, eventIdUuid, userIdUuid)
	if getEventErr != nil {
		if getEventErr == gorm.ErrRecordNotFound {
			return nil, &response.APIError{
				Code:    "EVENT_NOT_FOUND",
				Message: "Event with this id not found",
				Status:  404,
			}
		}

		s.logger.Error().Err(getEventErr).
			Str("event_id", eventId).
			Str("function", "EventRepository.GetEventForCheckin")
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error",
			Status:  500,
		}
	}

	if !event.AllowAllToScan && !event.ThisUserCanScan {
		return nil, &response.APIError{
			Code:    "SCANNER_NO_PERMISSION",
			Message: "This user doesn't have permission to be a scanner for this event",
			Status:  403,
		}
	}

	status, checkinTime, rowId, errCheckStatus := s.CheckCheckinStatus(ctx, eventIdUuid, user.RefID, user.ID, string(event.AttendenceType), orgCode, event.StartTime, event.EndTime)
	if errCheckStatus != nil {
		return nil, errCheckStatus
	}

	switch status {
	case string(dtoRes.FAIL):
		return nil, &response.APIError{
			Code:    "PARTICIPANT_NO_PERMISSION",
			Message: "Failed to check in to the event (late or no permission).",
			Status:  403,
		}

	case string(dtoRes.SUCCESS):
		scanRecord := entity.EventParticipants{
			EventID:          eventIdUuid,
			ScannedTimestamp: *checkinTime,
			ParticipantID:    user.ID,
			Organization:     orgEN,
			ScannedLocation:  entity.Point{X: scannedLocX, Y: scannedLocY},
			ScannerID:        &userIdUuid,
		}
		rowIdInsert, insertErr := s.repo.Event.InsertScanRecord(ctx, &scanRecord)
		if errors.Is(insertErr, entity.ErrAlreadyCheckedIn) {
			s.logger.Info().
				Uint64("participant ref_id", refIdUInt).
				Msg("concurrent scan already checked this participant in; answering duplicate")
			existingRowId, existingScannedAt, lookupErr := s.repo.Event.CheckEventParticipation(ctx, eventIdUuid, user.ID)
			if lookupErr != nil || existingRowId == nil {
				s.logger.Error().Err(lookupErr).
					Uint64("participant ref_id", refIdUInt).
					Msg("failed to load check-in row after insert conflict")
				return nil, &response.APIError{
					Code:    response.ErrInternalError,
					Message: "Internal DB error",
					Status:  500,
				}
			}
			status = string(dtoRes.DUPLICATE)
			checkinTime = existingScannedAt
			rowIdInsert, insertErr = existingRowId, nil
		}
		if insertErr != nil {
			s.logger.Error().Err(insertErr).
				Uint64("participant ref_id", refIdUInt).
				Str("function", "EventRepository.InsertScanRecord")
			return nil, &response.APIError{
				Code:    response.ErrInternalError,
				Message: "Internal DB error",
				Status:  500,
			}
		}

		rowId = rowIdInsert
	}

	raw := fmt.Appendf(nil, "%s.%s", checkinTime.Format(time.RFC3339Nano), rowId.String())
	checkInCode := base64.StdEncoding.EncodeToString(raw)

	// Finally, format response according to revealed_fields of this event
	responseBody := dtoRes.PostParticipantRes{
		FirstnameTH:     nil,
		SurnameTH:       nil,
		TitleTH:         nil,
		FirstnameEN:     nil,
		SurnameEN:       nil,
		TitleEN:         nil,
		RefID:           nil,
		OrganizationTH:  nil,
		OrganizationEN:  nil,
		CheckInTime:     *checkinTime,
		Status:          status,
		Code:            checkInCode,
		ProfileImageUrl: nil,
	}

	for _, field := range event.RevealedFields {
		switch field {
		case entity.ParticipantName:
			responseBody.FirstnameTH = CUNEXSuccess.FirstNameTH
			responseBody.FirstnameEN = CUNEXSuccess.FirstNameEN
			responseBody.TitleTH = user.TitleTH
			responseBody.SurnameTH = CUNEXSuccess.LastNameTH
			responseBody.SurnameEN = CUNEXSuccess.LastNameEN
			responseBody.TitleEN = user.TitleEN

		case entity.ParticipantOrganization:
			responseBody.OrganizationTH = orgTH
			responseBody.OrganizationEN = orgEN

		case entity.ParticipantPhoto:
			responseBody.ProfileImageUrl = CUNEXSuccess.ProfileImageUrl

		case entity.ParticipantRefID:
			temp := s.FormatRefIdToStr(refIdUInt)
			responseBody.RefID = &temp
		}
	}

	return &responseBody, nil
}

func firstNonBlank(values ...*string) *string {
	for _, value := range values {
		if value != nil && strings.TrimSpace(*value) != "" {
			return value
		}
	}
	return nil
}

// parseFacultyOrgCode parses CU NEX's facultyCode into the numeric code used
// by FACULTIES-restricted events. facultyCode isn't always numeric — CU NEX
// returns letter codes such as "BG" for newly-created cross-faculty programs
// — so a non-numeric or missing code returns (nil, "") rather than an error;
// it simply can't match any event's allowed-faculty list. When the raw value
// was non-empty but non-numeric, it is also returned so callers can log it.
func parseFacultyOrgCode(facultyCode *string) (code *uint8, rejectedRaw string) {
	if facultyCode == nil {
		return nil, ""
	}
	raw := strings.TrimSpace(*facultyCode)
	if raw == "" {
		return nil, ""
	}
	parsed, err := strconv.ParseUint(raw, 10, 8)
	if err != nil {
		return nil, raw
	}
	parsedCode := uint8(parsed)
	return &parsedCode, ""
}

// stripOwnerEntries drops any OWNER role from a managers_and_staff list.
// Ownership must never be settable through the update-event request body —
// it is always re-derived from the DB by the caller — otherwise a MANAGER
// (who is allowed to call UpdateEvent) could grant OWNER to themselves or
// anyone else simply by including an OWNER entry in the request.
func stripOwnerEntries(entries []dtoReq.ManagerStaffReq) []dtoReq.ManagerStaffReq {
	filtered := entries[:0:0]
	for _, person := range entries {
		if person.Role != string(entity.OWNER) {
			filtered = append(filtered, person)
		}
	}
	return filtered
}

func (s *service) ExportEventParticipants(ctx context.Context, eventID string, userID string) (string, []byte, *response.APIError) {
	eventUUID, err := uuid.Parse(eventID)
	if err != nil {
		return "", nil, &response.APIError{Code: response.ErrBadRequest, Message: "invalid event id", Status: 400}
	}
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return "", nil, &response.APIError{Code: response.ErrBadRequest, Message: "invalid user id", Status: 400}
	}

	role, err := s.repo.Event.GetUserRoleInEvent(eventUUID, userUUID, ctx)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil, &response.APIError{Code: response.ErrInternalError, Message: "failed to check export permission", Status: 500}
	}
	if role == nil || (*role != string(entity.OWNER) && *role != string(entity.MANAGER)) {
		return "", nil, &response.APIError{Code: response.ErrForbidden, Message: "only event owners and managers can export participants", Status: 403}
	}

	data, err := s.repo.Event.GetScannedParticipantsForExport(ctx, datatypes.UUID(eventUUID))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil, &response.APIError{Code: response.ErrNotFound, Message: "event not found", Status: 404}
	}
	if err != nil {
		return "", nil, &response.APIError{Code: response.ErrInternalError, Message: "failed to load participants", Status: 500}
	}

	content, err := buildParticipantWorkbook(data)
	if err != nil {
		return "", nil, &response.APIError{Code: response.ErrInternalError, Message: "failed to generate export", Status: 500}
	}

	name := sanitizeExportFilename(data.EventName)
	date := data.StartTime.In(thaiLoc).Format("20060102")
	return fmt.Sprintf("%s_attendance_%s.xlsx", name, date), content, nil
}

// recentParticipantsLimit mirrors the frontend's recent-scans panel size.
const recentParticipantsLimit = 8

func (s *service) GetRecentParticipants(ctx context.Context, eventID string, userID string) ([]dtoRes.RecentParticipantRes, *response.APIError) {
	eventUUID, err := uuid.Parse(eventID)
	if err != nil {
		return nil, &response.APIError{Code: response.ErrBadRequest, Message: "invalid event id", Status: 400}
	}
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, &response.APIError{Code: response.ErrBadRequest, Message: "invalid user id", Status: 400}
	}

	role, err := s.repo.Event.GetUserRoleInEvent(eventUUID, userUUID, ctx)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, &response.APIError{Code: response.ErrInternalError, Message: "failed to check permission", Status: 500}
	}
	if role == nil || (*role != string(entity.OWNER) && *role != string(entity.MANAGER)) {
		return nil, &response.APIError{Code: response.ErrForbidden, Message: "only event owners and managers can view recent participants", Status: 403}
	}

	rows, err := s.repo.Event.GetRecentScannedParticipants(ctx, datatypes.UUID(eventUUID), recentParticipantsLimit)
	if err != nil {
		return nil, &response.APIError{Code: response.ErrInternalError, Message: "failed to load recent participants", Status: 500}
	}

	data := make([]dtoRes.RecentParticipantRes, 0, len(rows))
	for _, row := range rows {
		data = append(data, dtoRes.RecentParticipantRes{
			RefID:       row.RefID,
			TitleTH:     row.TitleTH,
			FirstnameTH: row.FirstnameTH,
			SurnameTH:   row.SurnameTH,
			TitleEN:     row.TitleEN,
			FirstnameEN: row.FirstnameEN,
			SurnameEN:   row.SurnameEN,
			CheckInTime: row.ScannedTimestamp,
		})
	}
	return data, nil
}

func buildParticipantWorkbook(data *entity.EventParticipantExportData) ([]byte, error) {
	book := excelize.NewFile()
	defer func() { _ = book.Close() }()

	const sheet = "Participants"
	book.SetSheetName(book.GetSheetName(0), sheet)

	headers := []any{"Check-in time (GMT+7)", "User type", "Ref ID", "Name TH", "Name EN", "Affiliation", "Scanner Ref ID", "Comment"}
	if err := book.SetSheetRow(sheet, "A1", &headers); err != nil {
		return nil, err
	}

	for i, row := range data.Rows {
		values := []any{
			row.ScannedTimestamp.In(thaiLoc).Format("2006-01-02 15:04:05"),
			string(row.UserType),
			formatExportRefID(row.RefID),
			joinName(row.FirstnameTH, row.SurnameTH),
			joinName(row.FirstnameEN, row.SurnameEN),
			stringValue(row.Organization),
			formatOptionalExportRefID(row.ScannerRefID),
			stringValue(row.Comment),
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := book.SetSheetRow(sheet, cell, &values); err != nil {
			return nil, err
		}
	}

	if err := book.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return nil, err
	}
	if err := book.AutoFilter(sheet, "A1:H1", []excelize.AutoFilterOptions{}); err != nil {
		return nil, err
	}
	for column, width := range map[string]float64{"A": 22, "B": 12, "C": 14, "D": 28, "E": 28, "F": 28, "G": 16, "H": 40} {
		if err := book.SetColWidth(sheet, column, column, width); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	if err := book.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func joinName(first *string, last *string) string {
	return strings.TrimSpace(strings.Join([]string{stringValue(first), stringValue(last)}, " "))
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func formatExportRefID(value uint64) string {
	text := strconv.FormatUint(value, 10)
	if len(text) < 8 {
		return strings.Repeat("0", 8-len(text)) + text
	}
	return text
}

func formatOptionalExportRefID(value *uint64) string {
	if value == nil {
		return ""
	}
	return formatExportRefID(*value)
}

func sanitizeExportFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		default:
			return r
		}
	}, name)
	if name == "" {
		return "event"
	}
	return name
}

const ErrCodeEventNotActive = "EVENT_NOT_ACTIVE"

// returns (status, checkInTime, rowId (if duplication found), error)
func (s *service) CheckCheckinStatus(ctx context.Context, eventId datatypes.UUID, participantRefId uint64, participantId datatypes.UUID, attendanceType string, orgCode *uint8, eventStartTime time.Time, eventEndTime time.Time) (string, *time.Time, *datatypes.UUID, *response.APIError) {
	now := time.Now().UTC()

	// Must check if already checked in, regardless of attendance type
	rowId, scannedAt, err := s.repo.Event.CheckEventParticipation(ctx, eventId, participantId)
	if err != nil && err != gorm.ErrRecordNotFound {
		s.logger.Error().Err(err).
			Str("participant id", participantId.String()).
			Str("function", "EventRepository.CheckEventParticipation")
		return "", nil, nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error",
			Status:  500,
		}
	}
	if rowId != nil {
		return string(dtoRes.DUPLICATE), scannedAt, rowId, nil
	}

	// If FACULTIES or WHITELIST, must check for access
	if attendanceType == string(entity.AttendanceFaculties) || attendanceType == string(entity.AttendanceWhitelist) {
		allow, err := s.repo.Event.CheckEventAccess(ctx, orgCode, participantRefId, attendanceType, eventId)
		if err != nil {
			s.logger.Error().Err(err).
				Uint64("participant ref_id", participantRefId).
				Str("function", "EventRepository.CheckEventAccess")
			return "", nil, nil, &response.APIError{
				Code:    response.ErrInternalError,
				Message: "Internal DB error",
				Status:  500,
			}
		}

		if !allow {
			return string(dtoRes.FAIL), &now, nil, nil
		}
	}

	// Cannot check in before the event has started, or after it has ended
	if now.Before(eventStartTime.UTC()) || now.After(eventEndTime.UTC()) {
		return "", nil, nil, &response.APIError{
			Code:    ErrCodeEventNotActive,
			Message: "Event has not started or has already ended",
			Status:  403,
		}
	}

	return string(dtoRes.SUCCESS), &now, nil, nil
}

func canViewEventRoster(role *string) bool {
	return role != nil && (*role == string(entity.OWNER) || *role == string(entity.MANAGER))
}

func (s *service) GetOneEventService(eventIdStr string, userIdStr string, ctx context.Context) (*dtoRes.GetOneEventRes, *response.APIError) {
	eventIdErr := uuid.Validate(eventIdStr)
	if eventIdErr != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "Invalid URL path parameter 'id'",
			Status:  400,
		}
	}
	eventId := datatypes.UUID(datatypes.BinUUIDFromString(eventIdStr))

	userIdErr := uuid.Validate(userIdStr)
	if userIdErr != nil {
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Invalid user_id from JWT claim",
			Status:  500,
		}
	}
	userId := datatypes.UUID(datatypes.BinUUIDFromString(userIdStr))

	result, err := s.repo.Event.GetOneEvent(eventId, userId, ctx)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, &response.APIError{
				Code:    response.ErrNotFound,
				Message: "Event with this id not found",
				Status:  404,
			}
		} else {
			s.logger.Error().Err(err).
				Str("function", "EventRepository.GetOneEvent")
			return nil, &response.APIError{
				Code:    response.ErrInternalError,
				Message: "Internal DB error",
				Status:  500,
			}
		}
	}

	// Format each attribute
	canViewRoster := canViewEventRoster(result.Role)

	usersDTO := make([]dtoRes.GetOneEventUser, 0, len(result.EventUser))
	if canViewRoster && len(result.EventUser) > 0 {
		for _, user := range result.EventUser {
			u := user.User
			usersDTO = append(usersDTO, dtoRes.GetOneEventUser{
				RefID:         s.FormatRefIdToStr(u.RefID),
				UserType:      string(u.UserType),
				FirstnameTH:   u.FirstnameTH,
				SurnameTH:     u.SurnameTH,
				TitleTH:       u.TitleTH,
				FacultyNameTH: u.FacultyNameTH,
				FirstnameEN:   u.FirstnameEN,
				SurnameEN:     u.SurnameEN,
				TitleEN:       u.TitleEN,
				FacultyNameEN: u.FacultyNameEN,
				Role:          string(user.Role),
			})
		}
	}

	usersPendingDTO := make([]dtoRes.GetOneEventUserPending, 0, len(result.EventUserPending))
	if canViewRoster && len(result.EventUserPending) > 0 {
		for _, user := range result.EventUserPending {
			usersPendingDTO = append(usersPendingDTO, dtoRes.GetOneEventUserPending{
				RefID: s.FormatRefIdToStr(user.UserRefID),
				Role:  string(user.Role),
			})
		}
	}

	agendaDTO := make([]dtoRes.GetOneEventAgenda, 0, len(result.EventAgenda))
	if len(result.EventAgenda) > 0 {
		for _, slot := range result.EventAgenda {
			agendaDTO = append(agendaDTO, dtoRes.GetOneEventAgenda{
				ActivityName: slot.ActivityName,
				StartTime:    slot.StartTime.UTC(),
				EndTime:      slot.EndTime.UTC(),
			})
		}
	}

	allowedFacDTO := make([]dtoRes.GetOneEventAllowedFaculties, 0, len(result.EventAllowedFaculties))
	if len(result.EventAllowedFaculties) > 0 {
		for _, faculty := range result.EventAllowedFaculties {
			allowedFacDTO = append(allowedFacDTO, dtoRes.GetOneEventAllowedFaculties{
				FacultyNO: faculty.FacultyNO,
			})
		}
	}

	whitelistDTO := make([]dtoRes.GetOneEventWhitelist, 0, len(result.EventWhitelist))
	if canViewRoster && len(result.EventWhitelist) > 0 {
		for _, wl := range result.EventWhitelist {
			wlUser := wl.User
			whitelistDTO = append(whitelistDTO, dtoRes.GetOneEventWhitelist{
				RefID:         s.FormatRefIdToStr(wlUser.RefID),
				UserType:      string(wlUser.UserType),
				FirstnameTH:   wlUser.FirstnameTH,
				SurnameTH:     wlUser.SurnameTH,
				TitleTH:       wlUser.TitleTH,
				FacultyNameTH: wlUser.FacultyNameTH,
				FirstnameEN:   wlUser.FirstnameEN,
				SurnameEN:     wlUser.SurnameEN,
				TitleEN:       wlUser.TitleEN,
				FacultyNameEN: wlUser.FacultyNameEN,
			})
		}
	}

	whitelistPendingDTO := make([]dtoRes.GetOneEventWhitelistPending, 0, len(result.EventWhitelistPending))
	if canViewRoster && len(result.EventWhitelistPending) > 0 {
		for _, wl := range result.EventWhitelistPending {
			whitelistPendingDTO = append(whitelistPendingDTO, dtoRes.GetOneEventWhitelistPending{
				RefID: s.FormatRefIdToStr(wl.AttendeeRefID),
			})
		}
	}

	revealedFields := make([]string, 0, len(result.RevealedFields))
	for _, field := range result.RevealedFields {
		if field != "" {
			revealedFields = append(revealedFields, string(field))
		}
	}
	finalRes := dtoRes.GetOneEventRes{
		Name:             result.Name,
		Organizer:        result.Organizer,
		Description:      result.Description,
		StartTime:        result.StartTime.UTC(),
		EndTime:          result.EndTime.UTC(),
		Location:         result.Location,
		LocationLat:      result.LocationPoint.Y,
		LocationLong:     result.LocationPoint.X,
		TotalRegistered:  result.TotalRegistered,
		EvaluationForm:   result.EvaluationForm,
		AllowAllToScan:   result.AllowAllToScan,
		RevealedFields:   revealedFields,
		AttendanceType:   result.AttendenceType,
		Role:             result.Role,
		Agenda:           agendaDTO,
		User:             usersDTO,
		UserPending:      usersPendingDTO,
		AllowedFaculties: allowedFacDTO,
		WhiteList:        whitelistDTO,
		WhiteListPending: whitelistPendingDTO,
	}

	return &finalRes, nil
}

func (s *service) GetEventsValidateArgs(userIDStr string, queryParams map[string]string, ctx context.Context) (validated *GetEventsValidateArgsReturn, err *response.APIError) {
	uuidValidationErr := uuid.Validate(userIDStr)
	if uuidValidationErr != nil {
		return nil, &response.APIError{
			Code:    response.ErrBadRequest,
			Message: "Invalid UUID format for user_id from middleware",
			Status:  500,
		}
	}
	userID := datatypes.UUID(datatypes.BinUUIDFromString(userIDStr))

	// // User must exist
	_, userErr := s.repo.Auth.GetUserById(userID, ctx)
	if userErr != nil {
		if userErr == gorm.ErrRecordNotFound {
			return nil, &response.APIError{
				Code:    response.ErrNotFound,
				Message: "User not found",
				Status:  404,
			}
		}

		s.logger.Error().Err(userErr).
			Str("user_id", userIDStr).
			Str("function", "AuthRepository.GetUserById").
			Msg(fmt.Sprintf("Internal DB error: %s", userErr.Error()))
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error on getting user",
			Status:  500,
		}
	}

	pageQuery, pageOk := queryParams["page"]
	var page int
	if pageOk {
		pageInt, err := strconv.Atoi(pageQuery)
		if err != nil {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'page' must be int",
				Status:  400,
			}
		}
		if pageInt < 0 {
			// Paging is 0-based (page=0 is the first page); OFFSET uses
			// page*pageSize directly. Keep this message honest about that —
			// a client that "fixes" this by sending page=1 would silently
			// skip the first page of results.
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'page' must be 0 or greater",
				Status:  400,
			}
		}
		page = pageInt
	}

	size := 8
	sizeQuery, sizeOk := queryParams["pageSize"]
	if sizeOk {
		pageSizeInt, err := strconv.Atoi(sizeQuery)
		if err != nil {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'pageSize' must be int",
				Status:  400,
			}
		}
		if pageSizeInt < 1 || pageSizeInt > 10 {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'pageSize' must be within range [1, 10]",
				Status:  400,
			}
		}
		size = pageSizeInt
	}

	search := ""
	searchQuery, searchOk := queryParams["search"]
	if searchOk {
		search = strings.TrimSpace(searchQuery)
		if utf8.RuneCountInString(search) > 256 {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'search' longer than 256 characters",
				Status:  400,
			}
		}
	}

	var roles []string
	roleQuery, roleOk := queryParams["role"]
	if roleOk {
		for _, part := range strings.Split(roleQuery, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			parsedRole, roleErr := entity.ParseRole(trimmed)
			if roleErr != nil {
				return nil, &response.APIError{
					Code:    response.ErrBadRequest,
					Message: "URL query parameter 'role' must be a comma-separated list of owner, manager, staff",
					Status:  400,
				}
			}
			roles = append(roles, string(parsedRole))
		}
	}

	var date *time.Time
	dateQuery, dateOk := queryParams["date"]
	if dateOk {
		parsedDate, dateErr := time.ParseInLocation("2006-01-02", dateQuery, thaiLoc)
		if dateErr != nil {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'date' must be in YYYY-MM-DD format",
				Status:  400,
			}
		}
		date = &parsedDate
	}

	sort := "newest"
	sortQuery, sortOk := queryParams["sort"]
	if sortOk {
		if sortQuery != "newest" && sortQuery != "oldest" {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'sort' must be 'newest' or 'oldest'",
				Status:  400,
			}
		}
		sort = sortQuery
	}

	var mode GetEventsMode
	myeventsQuery, myeventsOk := queryParams["myevents"]
	if !myeventsOk {
		// 'myevents' not present -> get discovery events, which requires 'page'
		if !pageOk {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "Missing URL query parameter 'page'; required when 'myevents' is false or not given",
				Status:  400,
			}
		}
		mode = Discovery

	} else {
		myevents, myeventsErr := strconv.ParseBool(myeventsQuery)
		if myeventsErr != nil {
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "URL query parameter 'myevents' must be boolean",
				Status:  400,
			}
		}

		if !myevents && !pageOk {
			// 'myevents' false -> get Past Events, which requires 'page'
			return nil, &response.APIError{
				Code:    response.ErrBadRequest,
				Message: "Missing URL query parameter 'page'; required when 'myevents' is false or not given",
				Status:  400,
			}
		}

		if myevents {
			mode = MyEvents
		} else {
			mode = PastEvents
		}
	}

	return &GetEventsValidateArgsReturn{
		UserID:             userID,
		MyEvents:           mode,
		Page:               page,
		PageSize:           size,
		Search:             search,
		Roles:              roles,
		RoleFilterProvided: roleOk,
		Date:               date,
		Sort:               sort,
	}, nil
}

func (s *service) GetMyEventsService(userID datatypes.UUID, search string, ctx context.Context) (*[]dtoRes.GetEventsRes, *response.APIError) {
	args := repository.GetEventsArguments{
		UserID: userID,
		Search: search,
		Ctx:    ctx,
	}

	res, err := s.repo.Event.GetMyEvents(&args)
	if err != nil {
		s.logger.Error().Err(err).
			Str("user_id", userID.String()).
			Str("function", "EventRepository.GetMyEvents").
			Msg(fmt.Sprintf("Internal DB error: %s", err.Error()))
		return nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error on getting My Events",
			Status:  500,
		}
	}

	final := make([]dtoRes.GetEventsRes, 0, len(*res))
	s.getEventsDTOFormat(res, &final)
	return &final, nil
}

func (s *service) GetPastEventsService(args *GetEventsWithPaginationArgs) (*[]dtoRes.GetEventsRes, *response.Pagination, *response.APIError) {
	repoArgs := repository.GetEventsArguments{
		UserID:             args.UserID,
		Page:               args.Page,
		PageSize:           args.PageSize,
		Search:             args.Search,
		Roles:              args.Roles,
		RoleFilterProvided: args.RoleFilterProvided,
		Date:               args.Date,
		Sort:               args.Sort,
		Ctx:                args.Ctx,
	}

	res, total, hasNext, err := s.repo.Event.GetPastEvents(&repoArgs)
	if err != nil {
		s.logger.Error().Err(err).
			Str("user_id", args.UserID.String()).
			Str("function", "EventRepository.GetPastEvents").
			Msg(fmt.Sprintf("Internal DB error: %s", err.Error()))
		return nil, nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error on getting Past Events",
			Status:  500,
		}
	}

	final := make([]dtoRes.GetEventsRes, 0, len(*res))
	s.getEventsDTOFormat(res, &final)
	return &final, &response.Pagination{
		Page:     args.Page,
		PageSize: args.PageSize,
		Total:    total,
		HasNext:  hasNext,
	}, nil
}

func (s *service) GetDiscoveryEventsService(args *GetEventsWithPaginationArgs) (*[]dtoRes.GetDiscoveryEventsRes, *response.Pagination, *response.APIError) {
	repoArgs := repository.GetEventsArguments{
		UserID:   args.UserID,
		Page:     args.Page,
		PageSize: args.PageSize,
		Search:   args.Search,
		Ctx:      args.Ctx,
	}

	res, total, hasNext, err := s.repo.Event.GetDiscoveryEvents(&repoArgs)
	if err != nil {
		s.logger.Error().Err(err).
			Str("user_id", args.UserID.String()).
			Str("function", "EventRepository.GetDiscoveryEvents").
			Msg(fmt.Sprintf("Internal DB error: %s", err.Error()))
		return nil, nil, &response.APIError{
			Code:    response.ErrInternalError,
			Message: "Internal DB error on getting discovery events",
			Status:  500,
		}
	}

	final := make([]dtoRes.GetDiscoveryEventsRes, 0, len(*res))
	s.getDiscoveryEventsDTOFormat(res, &final)
	return &final, &response.Pagination{
		Page:     args.Page,
		PageSize: args.PageSize,
		Total:    total,
		HasNext:  hasNext,
	}, nil
}

func (s *service) getEventsDTOFormat(rawResult *[]entity.GetEventsQueryResult, result *[]dtoRes.GetEventsRes) {
	length := len(*rawResult)
	if length > 0 {
		for i := 0; i < length; i++ {
			*result = append(*result, dtoRes.GetEventsRes{
				ID:             (*rawResult)[i].ID.String(),
				Name:           (*rawResult)[i].Name,
				Organizer:      (*rawResult)[i].Organizer,
				Description:    (*rawResult)[i].Description,
				StartTime:      (*rawResult)[i].StartTime.UTC(),
				EndTime:        (*rawResult)[i].EndTime.UTC(),
				Location:       (*rawResult)[i].Location,
				Role:           (*rawResult)[i].Role,
				EvaluationForm: (*rawResult)[i].EvaluationForm,
			})
		}
	}
}

func (s *service) getDiscoveryEventsDTOFormat(rawResult *[]entity.GetDiscoveryEvents, result *[]dtoRes.GetDiscoveryEventsRes) {
	deref := *rawResult
	if len(deref) > 0 {
		for i := 0; i < len(deref); i++ {
			*result = append(*result, dtoRes.GetDiscoveryEventsRes{
				ID:             deref[i].ID.String(),
				Name:           deref[i].Name,
				Organizer:      deref[i].Organizer,
				Description:    deref[i].Description,
				StartTime:      deref[i].StartTime.UTC(),
				EndTime:        deref[i].EndTime.UTC(),
				Location:       deref[i].Location,
				EvaluationForm: deref[i].EvaluationForm,
				LocationLat:    deref[i].LocationPoint.Y,
				LocationLong:   deref[i].LocationPoint.X,
				AllowAllToScan: deref[i].AllowAllToScan,
			})
		}
	}
}

func (s *service) CreateEvent(ctx context.Context, req dtoReq.CreateEventReq, userId string) (*dtoRes.CreateEventRes, error) {
	userIdUUID, err := uuid.Parse(userId)
	if err != nil {
		return nil, errors.New("Invalid user id")
	}

	// The requester always becomes the event's owner. We derive this from their
	// authenticated identity rather than trusting the client to supply a correct
	// OWNER entry in managers_and_staff (it previously could omit one entirely,
	// silently creating events with no owner at all).
	req.ManagersAndStaff, err = s.ensureRequesterIsOwner(req.ManagersAndStaff, userIdUUID, ctx)
	if err != nil {
		return nil, err
	}

	payload, err := buildCreateOrUpdatePayload(req)
	if err != nil {
		return nil, err
	}
	return s.repo.Event.CreateEvent(ctx, payload)
}

var ErrUpdateEventForbidden = errors.New("Cannot update event; user is not owner or manager")

func (s *service) UpdateEvent(ctx context.Context, id string, userId string, req dtoReq.UpdateEventReq) (*dtoRes.UpdateEventRes, error) {
	idUUID, err := uuid.Parse(id)
	if err != nil {
		return nil, errors.New("Invalid event id")
	}
	userIdUUID, err := uuid.Parse(userId)
	if err != nil {
		return nil, errors.New("Invalid user id")
	}

	role, err := s.repo.Event.GetUserRoleInEvent(idUUID, userIdUUID, ctx)
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	if role == nil || (*role != string(entity.OWNER) && *role != string(entity.MANAGER)) {
		return nil, ErrUpdateEventForbidden
	}

	endTime, err := s.repo.Event.GetEventEndTime(idUUID, ctx)
	if err != nil {
		return nil, err
	}
	if time.Now().After(endTime) {
		return nil, errors.New("Cannot update event; event has already ended")
	}

	// UpdateEvent replaces event_users wholesale from managers_and_staff below.
	// Ownership can never be assigned through this endpoint — the client (e.g.
	// the edit form) never includes the OWNER entry, and a MANAGER (who is
	// allowed to call this endpoint) must not be able to grant OWNER to
	// themselves or anyone else by simply including an OWNER entry in the
	// request. Strip whatever the client sent for OWNER and re-derive it from
	// the DB every time.
	req.ManagersAndStaff = stripOwnerEntries(req.ManagersAndStaff)

	ownerRefID, ownerErr := s.repo.Event.GetEventOwnerRefID(idUUID, ctx)
	if ownerErr != nil && ownerErr != gorm.ErrRecordNotFound {
		return nil, ownerErr
	}
	if ownerErr == nil {
		req.ManagersAndStaff = append(req.ManagersAndStaff, dtoReq.ManagerStaffReq{
			RefID: ownerRefID,
			Role:  string(entity.OWNER),
		})
	}
	// ownerErr == gorm.ErrRecordNotFound: this event predates the owner fix
	// and has no owner row yet; leave it as-is until backfilled.

	payload, err := buildCreateOrUpdatePayload(dtoReq.CreateEventReq(req))
	if err != nil {
		return nil, err
	}
	return s.repo.Event.UpdateEvent(ctx, id, payload)
}

func buildCreateOrUpdatePayload(req dtoReq.CreateEventReq) (entity.CreateEventPayload, error) {
	if err := validateThaiTimezone(req.Timezone); err != nil {
		return entity.CreateEventPayload{}, err
	}

	if req.AllowAllToScan == nil {
		return entity.CreateEventPayload{}, fmt.Errorf("allow_all_to_scan is required")
	}

	at, err := entity.ParseAttendanceType(req.AttendanceType)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}

	// Time parsing and validation
	startTime, err := parseTime(req.StartTime)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}
	endTime, err := parseTime(req.EndTime)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}

	if !endTime.After(startTime) {
		return entity.CreateEventPayload{}, fmt.Errorf("end_time must be after start_time")
	}
	if !isSameDay(startTime, endTime) {
		return entity.CreateEventPayload{}, fmt.Errorf("start_time and end_time must be on the same day in timezone %s", entity.ThaiTZ)
	}

	// attendance_type=all -> attendee must be empty
	if at == entity.AttendanceAll && len(req.Attendee) != 0 {
		return entity.CreateEventPayload{}, fmt.Errorf("attendee must be empty when attendance_type=all")
	}

	revealedFields, err := entity.ParseParticipantFields(req.RevealedFields)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}

	if err := validateCoordinates(req.LocationLat, req.LocationLong); err != nil {
		return entity.CreateEventPayload{}, err
	}
	if err := validateEvaluationForm(req.EvaluationForm); err != nil {
		return entity.CreateEventPayload{}, err
	}

	// Point.X is longitude and Point.Y is latitude everywhere else in this
	// codebase (see DuplicateById and the read-back in GetOneEventService) —
	// keep create/update consistent with that convention.
	locationPoint := entity.Point{
		X: req.LocationLong,
		Y: req.LocationLat,
	}

	event := entity.Event{
		Name:        req.Name,
		Organizer:   req.Organizer,
		Description: &req.Description,

		StartTime: startTime,
		EndTime:   endTime,

		Location:       req.Location,
		LocationPoint:  locationPoint,
		AttendenceType: at,
		AllowAllToScan: *req.AllowAllToScan,
		EvaluationForm: &req.EvaluationForm,
		RevealedFields: revealedFields,
	}

	agendas, err := buildAgendas(req.Agenda, startTime, endTime)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}

	whitelist, faculties, err := buildAttendanceTargets(at, req.Attendee)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}

	// managers_and_staff -> EventUsersInput (ref_id + parsed role)
	eventUsersInput, err := buildEventUsersInput(req.ManagersAndStaff)
	if err != nil {
		return entity.CreateEventPayload{}, err
	}

	return entity.CreateEventPayload{
		Event:            event,
		Agendas:          agendas,
		Whitelist:        whitelist,
		AllowedFaculties: faculties,
		EventUsersInput:  eventUsersInput,
	}, nil

}

func buildEventUsersInput(in []dtoReq.ManagerStaffReq) ([]entity.EventUserInput, error) {
	if len(in) == 0 {
		return nil, nil
	}

	out := make([]entity.EventUserInput, 0, len(in))
	seenRole := make(map[uint64]string, len(in)) // ref_id -> role string
	ownerCount := 0

	for i, m := range in {
		r, err := entity.ParseRole(m.Role)
		if err != nil {
			return nil, err
		}
		if r != entity.OWNER && !isValidPersonRefID(m.RefID) {
			return nil, fmt.Errorf("managers_and_staff[%d].ref_id must be an 8-digit staff ID or a 10-digit student ID", i)
		}

		rs := string(r)
		if old, ok := seenRole[m.RefID]; ok {
			if old != rs {
				return nil, fmt.Errorf("duplicate ref_id with different role in managers_and_staff: %d", m.RefID)
			}
			continue
		}

		seenRole[m.RefID] = rs
		if r == entity.OWNER {
			ownerCount += 1
		}

		out = append(out, entity.EventUserInput{
			RefID: m.RefID,
			Role:  r,
		})
	}

	if ownerCount != 1 {
		return nil, fmt.Errorf("require exactly one owner in manager_and_staff")
	}

	return out, nil
}

// validateThaiTimezone enforces client timezone to be Asia/Bangkok only.
func validateThaiTimezone(tz string) error {
	if strings.TrimSpace(tz) != entity.ThaiTZ {
		return fmt.Errorf("timezone must be %s", entity.ThaiTZ)
	}
	return nil
}

// parseTime parses RFC3339 and enforces that it is UTC (Z / +00:00).
func parseTime(v string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(v))
	if err != nil {
		return time.Time{}, err
	}
	_, off := t.Zone()
	if off != 0 {
		return time.Time{}, fmt.Errorf("time must be UTC (use Z / +00:00)")
	}
	return t.UTC(), nil
}

// isSameDay checks whether two UTC instants are on the same calendar day in Thai timezone.
func isSameDay(aUTC, bUTC time.Time) bool {
	a := aUTC.In(thaiLoc)
	b := bUTC.In(thaiLoc)
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// isSameDay checks whether two UTC instants are on the same calendar day in Thai timezone.
func buildAgendas(in []dtoReq.CreateAgendaReq, eventStartUTC, eventEndUTC time.Time) ([]entity.EventAgenda, error) {
	if len(in) == 0 {
		return nil, nil
	}

	out := make([]entity.EventAgenda, 0, len(in))
	for _, a := range in {
		st, err := parseTime(a.StartTime)
		if err != nil {
			return nil, err
		}
		et, err := parseTime(a.EndTime)
		if err != nil {
			return nil, err
		}

		if !et.After(st) {
			return nil, fmt.Errorf("agenda end_time must be after start_time")
		}
		if !isSameDay(st, et) {
			return nil, fmt.Errorf("agenda start_time and end_time must be on the same day in timezone %s", entity.ThaiTZ)
		}
		if st.Before(eventStartUTC) || et.After(eventEndUTC) {
			return nil, fmt.Errorf("agenda time must be within event start_time and end_time")
		}

		out = append(out, entity.EventAgenda{
			ActivityName: a.ActivityName,
			StartTime:    st,
			EndTime:      et,
		})
	}
	return out, nil
}

// buildAttendanceTargets converts attendee list into whitelist/faculty rows based on attendance_type.
func buildAttendanceTargets(at entity.AttendanceType, attendee []any) ([]entity.EventWhitelist, []entity.EventAllowedFaculties, error) {
	switch at {
	case entity.AttendanceAll:
		return nil, nil, nil

	case entity.AttendanceWhitelist:
		if len(attendee) == 0 {
			return nil, nil, fmt.Errorf("attendee is required")
		}
		out := make([]entity.EventWhitelist, 0, len(attendee))
		for i, v := range attendee {
			ref, err := anyToUint64(v)
			if err != nil {
				return nil, nil, fmt.Errorf("attendee[%d] %w", i, err)
			}
			if !isValidPersonRefID(ref) {
				return nil, nil, fmt.Errorf("attendee[%d] must be an 8-digit staff ID or a 10-digit student ID", i)
			}
			out = append(out, entity.EventWhitelist{AttendeeRefID: ref})
		}
		return out, nil, nil

	case entity.AttendanceFaculties:
		if len(attendee) == 0 {
			return nil, nil, fmt.Errorf("attendee is required")
		}
		out := make([]entity.EventAllowedFaculties, 0, len(attendee))
		for i, v := range attendee {
			fno, err := anyToUint64(v)
			if err != nil {
				return nil, nil, fmt.Errorf("attendee[%d] %w", i, err)
			}
			if err := validateFacultyNo(fno); err != nil {
				return nil, nil, fmt.Errorf("attendee[%d] %w", i, err)
			}
			out = append(out, entity.EventAllowedFaculties{FacultyNO: uint8(fno)})
		}
		return nil, out, nil

	default:
		return nil, nil, fmt.Errorf("invalid attendance_type")
	}
}

var errNotWholeNumber = errors.New("must be a whole number")

// anyToUint64 converts JSON number/string into uint64.
func anyToUint64(v any) (uint64, error) {
	switch x := v.(type) {
	case uint64:
		return x, nil
	case int:
		if x < 0 {
			return 0, errNotWholeNumber
		}
		return uint64(x), nil
	case int64:
		if x < 0 {
			return 0, errNotWholeNumber
		}
		return uint64(x), nil
	case float64:
		if x < 0 || x != math.Trunc(x) || x >= math.MaxUint64 {
			return 0, errNotWholeNumber
		}
		return uint64(x), nil
	case string:
		u, err := strconv.ParseUint(strings.TrimSpace(x), 10, 64)
		if err != nil {
			return 0, errNotWholeNumber
		}
		return u, nil
	default:
		return 0, errNotWholeNumber
	}
}

// POST /events helper function.
// Ensures the authenticated requester ends up listed as the event's owner.
// If the client already listed an OWNER, it must match the requester (you
// cannot hand ownership to someone else on creation). If the client listed
// no OWNER at all, the requester is appended as owner automatically instead
// of silently creating an event with nobody attached to it.
func (s *service) ensureRequesterIsOwner(req []dtoReq.ManagerStaffReq, userId uuid.UUID, ctx context.Context) ([]dtoReq.ManagerStaffReq, error) {
	user, err := s.repo.Auth.GetUserById(datatypes.UUID(userId), ctx)
	if err != nil {
		return nil, err
	}

	for _, person := range req {
		if person.Role == string(entity.OWNER) {
			if user.RefID != person.RefID {
				return nil, errors.New("User must list themselves as the event's owner in managers_and_staff")
			}
			return req, nil
		}
	}

	return append(req, dtoReq.ManagerStaffReq{
		RefID: user.RefID,
		Role:  string(entity.OWNER),
	}), nil
}
