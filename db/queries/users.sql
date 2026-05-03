-- name: CreateUser :one
INSERT INTO core.users (id, email, password_hash, kyc_status)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM core.users WHERE email = $1;