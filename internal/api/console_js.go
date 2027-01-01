package api

import "net/http"

// The browser console has no SSH, so these routes do not exist there.
func (a *API) hostRoutes(*http.ServeMux) {}
func (a *API) fileRoutes(*http.ServeMux) {}
