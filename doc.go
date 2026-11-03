// Package postkeep is the embeddable library core for the Postkeep event inbox
// and job runner. Callers depend on this package and on the store interfaces;
// concrete drivers (for example store/sqlite) are wired at the edges.
package postkeep
