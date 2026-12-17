package httpapi

import (
	"context"
	"time"

	"desd-api/internal/db"
	"desd-api/internal/export"
	"desd-api/internal/ingest"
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
	CreateTask(ctx context.Context, taskID string, userID, empresaID int, totalFiles int, modelsCSV string) (int, error)
	SetTaskSampling(ctx context.Context, resultID, percent int, seed int64, totalPages int) error
	FinalizeIngestion(ctx context.Context, resultID int, totalFiles int, expectedItems int) (string, error)
	SetTaskStatus(ctx context.Context, resultID int, status string, totalFiles int) error
	GetTaskByCollectionID(ctx context.Context, taskID string) (*db.Result, error)
	ListTasks(ctx context.Context, allowedUserIDs []int, statusFilter, orderType, orderBy string) ([]db.Result, error)
	DeleteTask(ctx context.Context, taskID string) error
	ingest.FileRegistry
	ListResultFileMetadata(ctx context.Context, resultID int) ([]db.ResultFile, error)

	ListEmpresaModelos(ctx context.Context, empresaID int) ([]string, error)
	SetEmpresaModelos(ctx context.Context, empresaID int, models []string) ([]string, error)
	ListUserEmpresas(ctx context.Context, userID int) ([]db.Empresa, error)
	ListEmpresas(ctx context.Context) ([]db.Empresa, error)
	CreateEmpresa(ctx context.Context, codigo, nombre string, isActive bool) (*db.Empresa, error)
	UpdateEmpresa(ctx context.Context, id int, codigo, nombre *string, isActive *bool) (*db.Empresa, error)
	SetDefaultEmpresa(ctx context.Context, id int) (bool, error)
	DeleteEmpresa(ctx context.Context, id int) (bool, error)
	ListEmpresaMembers(ctx context.Context, empresaID int) ([]db.EmpresaMember, error)
	SetEmpresaMember(ctx context.Context, empresaID, userID int, role string, isActive *bool) (*db.EmpresaMember, error)
	RemoveEmpresaMember(ctx context.Context, empresaID, userID int) (bool, error)
	ListFileReportRows(ctx context.Context, allowedUserIDs []int, statusFilter string, fromTime, toTime *time.Time) ([]db.FileReportRow, error)
}
