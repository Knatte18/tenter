// attack_calls_amd64.s makes a system call as a program for the i386 processor does.

#include "textflag.h"

// func callAsI386()
TEXT ·callAsI386(SB), NOSPLIT, $0-0
	MOVL $20, AX
	INT  $0x80
	RET
