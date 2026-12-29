package github

import (
	"github.com/Herrscherd/herrscher-contracts/forge"
)

const (
	botType = "Bot"

	associationOwner            = "OWNER"
	associationMember           = "MEMBER"
	associationCollaborator     = "COLLABORATOR"
	associationContributor      = "CONTRIBUTOR"
	associationFirstTimer       = "FIRST_TIMER"
	associationFirstTimeContrib = "FIRST_TIME_CONTRIBUTOR"
	associationNone             = "NONE"
)

type actorWire struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
	Type  string `json:"type"`
}

func (a actorWire) forgeActor(association string) forge.Actor {
	return forge.Actor{
		Login:       a.Login,
		ID:          a.ID,
		Association: associationOf(association),
		Bot:         a.Type == botType,
	}
}

func associationOf(text string) forge.AuthorAssociation {
	switch text {
	case "", associationNone:
		return forge.AssociationNone
	case associationOwner:
		return forge.AssociationOwner
	case associationMember:
		return forge.AssociationMember
	case associationCollaborator:
		return forge.AssociationCollaborator
	case associationContributor:
		return forge.AssociationContributor
	case associationFirstTimer, associationFirstTimeContrib:
		return forge.AssociationFirstTimer
	}
	return forge.AssociationOther
}
