package httpapi

import (
	"context"
	"time"

	"desd-api/internal/db"
	"desd-api/internal/export"
)

type Store interface {
	export.ResultStore

	Ping(ctx context.Context) error
	RecordActivity(ctx context.Context, event db.ActivityEvent) error
	ListActivity(ctx context.Context, filter db.ActivityFilter) ([]db.ActivityEvent, error)
	ProcessingStatistics(ctx context.Context, filter db.StatisticsFilter) ([]db.DailyUserProcessing, error)

	GetUserByUsername(ctx context.Context, username string) (*db.User, error)
	GetUserByID(ctx context.Context, id int) (*db.User, error)
	ListUsers(ctx context.Context, roleFilter string) ([]db.User, error)
	CreateUser(ctx context.Context, username, rawPassword, role string, isActive bool) (*db.User, error)
	UpdateUser(ctx context.Context, id int, username, rawPassword, role *string, isActive *bool) (*db.User, error)
	UpdateUserPassword(ctx context.Context, id int, rawPassword string) (bool, error)
	DeleteUser(ctx context.Context, id int) (bool, error)
	GetAssignedUserIDs(ctx context.Context, encargadoID int) ([]int, error)
	ListAssignedUsers(ctx context.Context, encargadoID int) ([]db.User, error)
	SetAssignedUsers(ctx context.Context, encargadoID int, userIDs []int) ([]db.User, error)
	AssignUserToEncargado(ctx context.Context, encargadoID, userID int) error
	UnassignUserFromEncargado(ctx context.Context, encargadoID, userID int) (bool, error)
	CanUserAccessOwner(ctx context.Context, viewer *db.User, ownerUserID int) (bool, error)

	IsIPAllowed(ctx context.Context, rawIP string) (bool, error)
	ListAllowedIPs(ctx context.Context) ([]db.AllowedIP, error)
	GetAllowedIP(ctx context.Context, id int) (*db.AllowedIP, error)
	CreateAllowedIP(ctx context.Context, ip string, isActive bool) (*db.AllowedIP, error)
	UpdateAllowedIP(ctx context.Context, id int, ip *string, isActive *bool) (*db.AllowedIP, error)
	DeleteAllowedIP(ctx context.Context, id int) (bool, error)

	TaskExists(ctx context.Context, taskID string) (bool, error)
	AllocateUniqueTaskID(ctx context.Context, requested string) (string, error)
	CreateTask(ctx context.Context, taskID string, userID int, totalFiles int, modelsCSV string) (int, error)
	FinalizeIngestion(ctx context.Context, resultID int, totalFiles int, expectedItems int) (string, error)
	SetTaskStatus(ctx context.Context, resultID int, status string, totalFiles int) error
	GetTaskByCollectionID(ctx context.Context, taskID string) (*db.Result, error)
	ListTasks(ctx context.Context, allowedUserIDs []int, statusFilter, orderType, orderBy string) ([]db.Result, error)
	DeleteTask(ctx context.Context, taskID string) error
	InsertResultFiles(ctx context.Context, resultID int, taskID string, files []db.ResultFile) error
	ListResultFileMetadata(ctx context.Context, resultID int) ([]db.ResultFile, error)
	ListFileReportRows(ctx context.Context, allowedUserIDs []int, statusFilter string, fromTime, toTime *time.Time) ([]db.FileReportRow, error)
}
