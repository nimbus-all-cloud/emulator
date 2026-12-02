# 1. Define the IAM User
resource "aws_iam_user" "admin_user" {
  name = var.iam_username
  path = "/"

  tags = {
    Environment = "Production"
    Role        = "Administrator"
  }
}

# 2. Create an Administrators IAM Group
resource "aws_iam_group" "admins" {
  name = "administrators"
  path = "/"
}

# 3. Add the IAM User to the Administrators Group
resource "aws_iam_group_membership" "admin_team" {
  name = "admin-group-membership"

  users = [
    aws_iam_user.admin_user.name
  ]

  group = aws_iam_group.admins.name
}

# 4. Attach the AWS-managed AdministratorAccess Policy to the Group
resource "aws_iam_group_policy_attachment" "admin_policy_attach" {
  group      = aws_iam_group.admins.name
  policy_arn = "arn:aws:iam::aws:policy/AdministratorAccess"
}

# 5. Enable AWS Console Login (Creates a password)
resource "aws_iam_user_login_profile" "admin_login" {
  user                    = aws_iam_user.admin_user.name
  password_reset_required = true
}

# ==========================================
# Secure Credential Management (No Password Outputs)
# ==========================================

# Automatically write Rodrigo's temporary password to a secure local file
resource "local_sensitive_file" "admin_password_file" {
  content  = aws_iam_user_login_profile.admin_login.password
  filename = "${path.module}/password.txt"

  # Sets file permissions so only your local user can read it (chmod 600)
  file_permission = "0600"
}

# ==========================================
# Metadata Outputs
# ==========================================

# Fetches your specific AWS account ID dynamically to build the login URL
data "aws_caller_identity" "current" {}

output "aws_console_login_url" {
  value       = "https://${data.aws_caller_identity.current.account_id}://"
  description = "The specific URL the admin user should use to sign in."
}

output "admin_username" {
  value       = aws_iam_user.admin_user.name
  description = "The username for console login."
}
