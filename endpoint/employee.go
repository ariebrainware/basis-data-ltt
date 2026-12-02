package endpoint

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// normalizeEmployeeDate parses and normalizes a date string to YYYY-MM-DD format
func normalizeEmployeeDate(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("date is required")
	}

	if len(raw) >= 10 {
		candidate := raw[:10]
		if _, err := time.Parse("2006-01-02", candidate); err == nil {
			return candidate, nil
		}
	}

	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed.Format("2006-01-02"), nil
	}

	if _, err := time.Parse("2006-01-02", raw); err != nil {
		return "", err
	}

	return raw, nil
}

// CreateEmployee godoc
// @Summary      Create a new employee
// @Description  Add a new employee to the system
// @Tags         Employee
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        request body model.CreateEmployeeRequest true "Employee information"
// @Success      200 {object} util.APIResponse{data=model.Employee} "Employee created"
// @Failure      400 {object} util.APIResponse "Invalid request body or validation failure"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /employee [post]
// resolveFingerprintID validates a requested fingerprint machine ID for an employee.
// It returns nil for 0 (unlink), rejects IDs held by another active employee, and
// releases IDs still held by soft-deleted employees so they can be reused.
func resolveFingerprintID(c *gin.Context, db *gorm.DB, requested int, employeeID uint) (*int, bool) {
	if requested == 0 {
		return nil, true
	}
	var holder model.Employee
	err := db.Unscoped().Where("fingerprint_id = ? AND id <> ?", requested, employeeID).First(&holder).Error
	if err == gorm.ErrRecordNotFound {
		return &requested, true
	}
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to check fingerprint ID", Err: err})
		return nil, false
	}
	if !holder.DeletedAt.Valid {
		util.CallUserError(c, util.APIErrorParams{
			Msg: fmt.Sprintf("Fingerprint ID %d is already linked to %s", requested, holder.FullName),
			Err: fmt.Errorf("duplicate fingerprint_id: %d", requested),
		})
		return nil, false
	}
	if err := db.Unscoped().Model(&holder).Update("fingerprint_id", nil).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to release fingerprint ID", Err: err})
		return nil, false
	}
	return &requested, true
}

func CreateEmployee(c *gin.Context) {
	var req model.CreateEmployeeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid request body",
			Err: err,
		})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	// Normalize date fields
	normalizedJoinedDate, err := normalizeEmployeeDate(req.JoinedDate)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid joined_date format. Use YYYY-MM-DD or RFC3339",
			Err: err,
		})
		return
	}

	// Trim and validate NIK before using it for duplicate checks / persistence.
	req.NIK = strings.TrimSpace(req.NIK)
	if req.NIK == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid request body",
			Err: fmt.Errorf("nik is required"),
		})
		return
	}

	// Check if NIK already exists
	var existing model.Employee
	if err := db.Unscoped().Where("nik = ?", req.NIK).First(&existing).Error; err == nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Employee with this NIK already exists",
			Err: fmt.Errorf("duplicate NIK: %s", req.NIK),
		})
		return
	} else if err != gorm.ErrRecordNotFound {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to check existing NIK",
			Err: err,
		})
		return
	}

	// Create employee record
	fullName := util.NormalizeName(req.FullName)
	gender := strings.TrimSpace(req.Gender)
	address := strings.TrimSpace(req.Address)
	religion := strings.TrimSpace(req.Religion)
	phoneNumber := strings.TrimSpace(req.PhoneNumber)
	email := strings.TrimSpace(req.Email)
	position := strings.TrimSpace(req.Position)

	if fullName == "" || gender == "" || address == "" || religion == "" || phoneNumber == "" || email == "" || position == "" {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body", Err: fmt.Errorf("missing required fields")})
		return
	}
	if req.BaseSalary < 0 || req.LunchMoney < 0 {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: base_salary and lunch_money must be >= 0", Err: fmt.Errorf("salary must be >= 0")})
		return
	}

	employee := model.Employee{
		NIK:         req.NIK,
		FullName:    fullName,
		Gender:      gender,
		Address:     address,
		Religion:    religion,
		PhoneNumber: phoneNumber,
		Email:       email,
		JoinedDate:  normalizedJoinedDate,
		Position:    position,
		BaseSalary:  req.BaseSalary,
		LunchMoney:  req.LunchMoney,
		BirthDate:   strings.TrimSpace(req.BirthDate),
	}
	if req.FingerprintID != nil {
		fingerprintID, ok := resolveFingerprintID(c, db, *req.FingerprintID, 0)
		if !ok {
			return
		}
		employee.FingerprintID = fingerprintID
	}

	if err := db.Create(&employee).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to create employee",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Employee created",
		Data: employee,
	})
}

// ListEmployees godoc
// @Summary      List all employees
// @Description  Get a paginated list of employees with optional keyword filtering
// @Tags         Employee
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        limit query int false "Limit number of results" default(100)
// @Param        offset query int false "Offset for pagination" default(0)
// @Param        keyword query string false "Search keyword for employee full_name, NIK, email, phone number, or position"
// @Success      200 {object} util.APIResponse{data=[]model.Employee} "Employees retrieved"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /employee [get]
func ListEmployees(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	keyword := c.Query("keyword")

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	query := db.Model(&model.Employee{})
	if keyword != "" {
		kw := "%" + keyword + "%"
		query = query.Where("full_name LIKE ? OR nik LIKE ? OR email LIKE ? OR phone_number LIKE ? OR position LIKE ?", kw, kw, kw, kw, kw)
	}

	var employees []model.Employee
	if err := query.Limit(limit).Offset(offset).Find(&employees).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to retrieve employees",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Employees retrieved",
		Data: employees,
	})
}

// GetEmployeeInfo godoc
// @Summary      Get employee details
// @Description  Retrieve details of a specific employee by ID
// @Tags         Employee
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Employee ID"
// @Success      200 {object} util.APIResponse{data=model.Employee} "Employee details retrieved"
// @Failure      404 {object} util.APIResponse "Employee not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /employee/{id} [get]
func GetEmployeeInfo(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing employee ID",
			Err: fmt.Errorf("employee ID is required"),
		})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	var employee model.Employee
	if err := db.First(&employee, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			util.CallErrorNotFound(c, util.APIErrorParams{
				Msg: "Employee not found",
				Err: err,
			})
		} else {
			util.CallServerError(c, util.APIErrorParams{
				Msg: "Database error",
				Err: err,
			})
		}
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Employee retrieved",
		Data: employee,
	})
}

// UpdateEmployee godoc
// @Summary      Update employee details
// @Description  Update details of an existing employee by ID
// @Tags         Employee
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Employee ID"
// @Param        request body model.UpdateEmployeeRequest true "Updated employee information"
// @Success      200 {object} util.APIResponse{data=model.Employee} "Employee updated"
// @Failure      400 {object} util.APIResponse "Invalid request body or validation failure"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      404 {object} util.APIResponse "Employee not found"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /employee/{id} [patch]
func UpdateEmployee(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing employee ID",
			Err: fmt.Errorf("employee ID is required"),
		})
		return
	}

	var req model.UpdateEmployeeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid request body",
			Err: err,
		})
		return
	}
	if req.NIK == nil && req.FullName == nil && req.Gender == nil && req.Address == nil && req.Religion == nil && req.PhoneNumber == nil && req.Email == nil && req.JoinedDate == nil && req.Position == nil && req.BaseSalary == nil && req.LunchMoney == nil && req.BirthDate == nil && req.FingerprintID == nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "No fields to update", Err: fmt.Errorf("empty update payload")})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	var employee model.Employee
	if err := db.First(&employee, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			util.CallErrorNotFound(c, util.APIErrorParams{
				Msg: "Employee not found",
				Err: err,
			})
		} else {
			util.CallServerError(c, util.APIErrorParams{
				Msg: "Database error",
				Err: err,
			})
		}
		return
	}

	// Validate NIK uniqueness if updated
	if req.NIK != nil {
		nik := strings.TrimSpace(*req.NIK)
		if nik == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: nik must not be empty", Err: fmt.Errorf("nik must not be empty")})
			return
		}

		var existing model.Employee
		if err := db.Unscoped().Where("nik = ? AND id != ?", nik, employee.ID).First(&existing).Error; err == nil {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "Another employee with this NIK already exists",
				Err: fmt.Errorf("duplicate NIK: %s", nik),
			})
			return
		} else if err != gorm.ErrRecordNotFound {
			util.CallServerError(c, util.APIErrorParams{
				Msg: "Failed to check existing NIK",
				Err: err,
			})
			return
		}
		employee.NIK = nik
	}

	// Update fields if provided
	if req.FullName != nil {
		fullName := util.NormalizeName(*req.FullName)
		if fullName == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: full_name must not be empty", Err: fmt.Errorf("full_name must not be empty")})
			return
		}
		employee.FullName = fullName
	}
	if req.Gender != nil {
		gender := strings.TrimSpace(*req.Gender)
		if gender == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: gender must not be empty", Err: fmt.Errorf("gender must not be empty")})
			return
		}
		employee.Gender = gender
	}
	if req.Address != nil {
		address := strings.TrimSpace(*req.Address)
		if address == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: address must not be empty", Err: fmt.Errorf("address must not be empty")})
			return
		}
		employee.Address = address
	}
	if req.Religion != nil {
		religion := strings.TrimSpace(*req.Religion)
		if religion == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: religion must not be empty", Err: fmt.Errorf("religion must not be empty")})
			return
		}
		employee.Religion = religion
	}
	if req.PhoneNumber != nil {
		phoneNumber := strings.TrimSpace(*req.PhoneNumber)
		if phoneNumber == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: phone_number must not be empty", Err: fmt.Errorf("phone_number must not be empty")})
			return
		}
		employee.PhoneNumber = phoneNumber
	}
	if req.Email != nil {
		email := strings.TrimSpace(*req.Email)
		if email == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: email must not be empty", Err: fmt.Errorf("email must not be empty")})
			return
		}
		employee.Email = email
	}
	if req.JoinedDate != nil {
		joinedDate := strings.TrimSpace(*req.JoinedDate)
		if joinedDate == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: joined_date must not be empty", Err: fmt.Errorf("joined_date must not be empty")})
			return
		}
		normalizedJoinedDate, err := normalizeEmployeeDate(joinedDate)
		if err != nil {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "Invalid joined_date format. Use YYYY-MM-DD or RFC3339",
				Err: err,
			})
			return
		}
		employee.JoinedDate = normalizedJoinedDate
	}
	if req.Position != nil {
		position := strings.TrimSpace(*req.Position)
		if position == "" {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: position must not be empty", Err: fmt.Errorf("position must not be empty")})
			return
		}
		employee.Position = position
	}
	if req.BaseSalary != nil {
		if *req.BaseSalary < 0 {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: base_salary must be >= 0", Err: fmt.Errorf("invalid base_salary")})
			return
		}
		employee.BaseSalary = *req.BaseSalary
	}
	if req.LunchMoney != nil {
		if *req.LunchMoney < 0 {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body: lunch_money must be >= 0", Err: fmt.Errorf("invalid lunch_money")})
			return
		}
		employee.LunchMoney = *req.LunchMoney
	}
	if req.BirthDate != nil {
		// Optional field: an empty string clears it.
		employee.BirthDate = strings.TrimSpace(*req.BirthDate)
	}
	if req.FingerprintID != nil {
		fingerprintID, ok := resolveFingerprintID(c, db, *req.FingerprintID, employee.ID)
		if !ok {
			return
		}
		employee.FingerprintID = fingerprintID
	}

	if err := db.Save(&employee).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to update employee",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Employee updated",
		Data: employee,
	})
}

// DeleteEmployee godoc
// @Summary      Delete an employee
// @Description  Soft delete an employee by ID
// @Tags         Employee
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Employee ID"
// @Success      200 {object} util.APIResponse "Employee deleted"
// @Failure      404 {object} util.APIResponse "Employee not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /employee/{id} [delete]
func DeleteEmployee(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing employee ID",
			Err: fmt.Errorf("employee ID is required"),
		})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	var employee model.Employee
	if err := db.First(&employee, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			util.CallErrorNotFound(c, util.APIErrorParams{
				Msg: "Employee not found",
				Err: err,
			})
		} else {
			util.CallServerError(c, util.APIErrorParams{
				Msg: "Database error",
				Err: err,
			})
		}
		return
	}

	if err := db.Delete(&employee).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to delete employee",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Employee deleted",
		Data: nil,
	})
}
