package models

// TemplateUserDataOnly sets the app's own copy and mirror parts aside, so the
// template's tests in server/routes see only their own test parts and the
// template's. restore puts the app's parts back. For tests only.
func TemplateUserDataOnly() ( restore func() ) {
	saved := userDataParts
	userDataParts = templateUserData()
	restore = func() { userDataParts = saved }
	return
}
