# LTT Backend API Overview

## API Base Information

- **Base URL**: `http://localhost:19091`
- **Swagger Documentation**: `http://localhost:19091/swagger/index.html`
- **API Version**: 1.0
- **License**: MIT

## Authentication

The API uses two types of authentication:

1. **Bearer Token Authentication** (`Authorization` header)
   - Format: `Authorization: Bearer <JWT_token>`
   - Used for initial authentication

2. **Session Token Authentication** (`session-token` header)
   - Format: `session-token: <session_token>`
   - Used for authenticated requests after login

## Endpoint Summary

### Authentication (Public)
| Method | Endpoint | Description | Auth Required |
|--------|----------|-------------|---------------|
| POST | `/login` | User login | No |
| POST | `/user` | Create a staff account (Admin only; public signup is closed) | Yes (Admin) |
| GET | `/token/validate` | Validate session token | Yes (Session) |
| DELETE | `/logout` | User logout | Yes (Session) |

### Patient Management
| Method | Endpoint | Description | Auth Required | Role |
|--------|----------|-------------|---------------|------|
| POST | `/patient` | Create patient (public) | No | - |
| GET | `/patient` | List patients | Yes | Admin |
| GET | `/patient/{id}` | Get patient details | Yes | Admin |
| PATCH | `/patient/{id}` | Update patient | Yes | Admin |
| DELETE | `/patient/{id}` | Delete patient | Yes | Admin |

### Disease Management
| Method | Endpoint | Description | Auth Required | Role |
|--------|----------|-------------|---------------|------|
| GET | `/disease` | List diseases | Yes | Admin |
| POST | `/disease` | Create disease | Yes | Admin |
| GET | `/disease/{id}` | Get disease details | Yes | Admin |
| PATCH | `/disease/{id}` | Update disease | Yes | Admin |
| DELETE | `/disease/{id}` | Delete disease | Yes | Admin |

### Treatment Management
| Method | Endpoint | Description | Auth Required | Role |
|--------|----------|-------------|---------------|------|
| GET | `/treatment` | List treatments | Yes | Admin, Therapist |
| POST | `/treatment` | Create treatment | Yes | Admin, Therapist |
| PATCH | `/treatment/{id}` | Update treatment | Yes | Admin, Therapist |
| DELETE | `/treatment/{id}` | Delete treatment | Yes | Admin, Therapist |

### Therapist Management
| Method | Endpoint | Description | Auth Required | Role |
|--------|----------|-------------|---------------|------|
| GET | `/therapist` | List therapists | Yes | Admin |
| POST | `/therapist` | Create therapist | Yes | Admin |
| GET | `/therapist/{id}` | Get therapist details | Yes | Admin |
| PATCH | `/therapist/{id}` | Update therapist | Yes | Admin |
| PUT | `/therapist/{id}` | Approve therapist | Yes | Admin |
| DELETE | `/therapist/{id}` | Delete therapist | Yes | Admin |

### Expense Management
| Method | Endpoint | Description | Auth Required | Role |
|--------|----------|-------------|---------------|------|
| GET | `/expense` | List expenses (with pagination and filtering) | Yes | Admin |
| GET | `/expense/summary` | Get aggregated expense summary & breakdown | Yes | Admin |
| POST | `/expense` | Create expense record | Yes | Admin |
| GET | `/expense/{id}` | Get expense details | Yes | Admin |
| PATCH | `/expense/{id}` | Update expense record | Yes | Admin |
| DELETE | `/expense/{id}` | Delete expense record | Yes | Admin |

### Transaction Management
| Method | Endpoint | Description | Auth Required | Role |
|--------|----------|-------------|---------------|------|
| GET | `/transaction` | List transactions (with pagination and date filtering) | Yes | Admin, Front Desk, Back Office |
| GET | `/transaction/{id}` | Get transaction details | Yes | Admin, Front Desk, Back Office |
| PATCH | `/transaction/{id}` | Update transaction record (amount, remarks, payment_method, payment_status, attachment_path, items) | Yes | Admin, Front Desk, Back Office |
| POST | `/transaction/upload` | Upload transaction attachment (pdf, jpeg, png, heic up to 5MB) | Yes | Admin, Front Desk, Back Office |

## User Roles

1. **Admin** (role_id: 1) — master account
   - Full access to all endpoints
   - Only role that can delete patients, treatments, therapists and diseases
   - Only role that can manage users and assign roles (`PATCH /user/:id/role`)

2. **Patient** (role_id: 2)
   - Limited access (not documented in current API)

3. **Therapist** (role_id: 3)
   - Can manage treatments assigned to them
   - Can view patients (through treatment context)

4. **Front Desk** (role_id: 6)
   - Registers and updates patients
   - Creates and updates treatment sessions, uploads treatment attachments
   - Reads therapists and diseases (for the treatment form)
   - Views and updates transactions (payments, invoices, receipts) and reads items; transactions are created with the treatment
   - No access to pricing, stock management, expenses or HR

5. **Back Office** (role_id: 7)
   - Manages pricing (incl. therapist commission), items/stock, transactions, expenses, employees, attendance and leave
   - Read-only access to patients, treatments and therapists (for reports and invoices)
   - Cannot create or edit patients or treatments

> role_id 4 and 5 are legacy roles in existing databases and are not used for
> permissions; the staff roles therefore use 6 and 7.

### Creating an account

Public `/signup` is closed. Only an Admin can create accounts, with
`POST /user`:

```json
{ "name": "Wulan", "email": "wulan@example.com", "role_id": 6, "password": "optional" }
```

`role_id` must be 1 (Admin), 6 (Front Desk) or 7 (Back Office); therapist
accounts come from therapist registration. When `password` is omitted the
shared default password is used and the user must change it on first login.
A given password must be at least 8 characters.

### Forced password change

While an account uses the shared default password (`must_change_password` on
the user, also returned by login) the API only accepts `GET /user/:id`,
`PATCH /user`, `POST /verify-password` and `DELETE /logout`. Any other request
returns 403 with `"error": "password change required"`. Setting a new password
with `PATCH /user` clears the flag and logs the user out so they sign in with
the new password.

### Deactivating an account and resetting a password (Admin only)

- `PATCH /user/:id/status` with `{"active": false}` deactivates an account: the
  user is logged out immediately and login returns 403 with
  `"error": "account deactivated"`. Their data is kept; `{"active": true}`
  re-activates it. The user list includes `deactivated_at` (null when active).
- `POST /user/:id/reset-password` with an optional `{"password": "..."}` (at
  least 8 characters) sets a new password. With no password the shared default
  is used and the user must change it at next login. The user is logged out and
  a locked account (too many failed logins) is unlocked.

An admin cannot deactivate or reset their own account.

### Assigning a role

`PATCH /user/:id/role` (Admin only) with body `{"role_id": 6}`. The user's
sessions are revoked so the new permissions apply on their next login. An admin
cannot change their own role. Role 3 (Therapist) can only be given to a user who
already has a therapist record with the same email; otherwise register them as
a therapist.

## Response Format

All API responses follow a standard format:

### Success Response
```json
{
  "success": true,
  "error": "",
  "msg": "Operation successful",
  "data": { ... }
}
```

### Error Response
```json
{
  "success": false,
  "error": "Error description",
  "msg": "User-friendly message",
  "data": {}
}
```

## Common Query Parameters

### Pagination
- `limit` - Number of results to return (integer)
- `offset` - Number of results to skip (integer)

### Filtering
- `keyword` - Search keyword for text fields (string)
- `group_by_date` - Filter by date range (string)
  - Options: `last_2_days`, `last_3_months`, `last_6_months`

### Treatment-specific
- `therapist_id` - Filter by therapist ID (integer)
- `filter_by_therapist` - Filter by logged-in therapist (boolean)

## Sample Request/Response

### Login Request
```bash
curl -X POST http://localhost:19091/login \
  -H "Content-Type: application/json" \
  -d '{
    "email": "user@example.com",
    "password": "password123"
  }'
```

### Login Response
```json
{
  "success": true,
  "error": "",
  "msg": "Login successful",
  "data": {
    "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
    "role": "Admin",
    "user_id": 1
  }
}
```

### Authenticated Request
```bash
curl -X GET http://localhost:19091/patient \
  -H "Authorization: Bearer <jwt_token>" \
  -H "session-token: <session_token>"
```

## Getting Started

1. **Start the server**
   ```bash
   go run main.go
   ```

2. **Access Swagger UI**
   - Open browser: `http://localhost:19091/swagger/index.html`
   - The Swagger UI is publicly accessible and does not require authentication
   - View all endpoints, request/response schemas, and API documentation

3. **Test Authentication**
   - Ask an Admin to create your account (`POST /user`, or the Pengguna page in the web app)
   - Use the `/login` endpoint to get tokens
   - Click "Authorize" in Swagger UI and enter tokens to test protected endpoints

4. **Explore Endpoints**
   - Try out endpoints directly from Swagger UI
   - View request/response schemas
   - Test with sample data

## Development Notes

### Regenerating Documentation

When API endpoints are modified:

```bash
# Install swag CLI (first time only)
go install github.com/swaggo/swag/cmd/swag@latest

# Generate documentation
swag init --parseDependency --parseInternal
```

### Adding New Endpoints

1. Add Swagger annotations to handler function
2. Run `swag init` to regenerate docs
3. Restart server
4. Check Swagger UI for new endpoint

### Example Annotation
```go
// GetExample godoc
// @Summary      Example endpoint
// @Description  Detailed description
// @Tags         Example
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Item ID"
// @Success      200 {object} util.APIResponse
// @Router       /example/{id} [get]
func GetExample(c *gin.Context) {
    // handler code
}
```
