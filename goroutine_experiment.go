package main

import (
	"fmt"
	"sync"
	"time"
)

func main() {
	// wg := sync.WaitGroup{}
	// wg.Go(func() {
	// 	for i := 1; i <= 5; i++ {
	// 		fmt.Println("Background task running: ", i)
	// 		time.Sleep(time.Second)
	// 	}
	// })

	// for i := 1; i <= 5; i++ {
	// 	fmt.Println("Main task running: ", i)
	// 	time.Sleep(700 * time.Millisecond)
	// }

	// wg.Wait()
	var wg sync.WaitGroup

	wg.Go(func() {
		fmt.Println("Task A started")
		time.Sleep(3 * time.Second)
		fmt.Println("Task A finished")
	})

	wg.Go(func() {
		fmt.Println("Task B started")
		time.Sleep(1 * time.Second)
		fmt.Println("Task B finished")
	})

	wg.Wait()

	fmt.Println("Main finished")

}
