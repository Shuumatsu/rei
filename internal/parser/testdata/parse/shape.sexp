(type Shape (sum (variant Circle (radius Float)) (variant Rect (w Float) (h Float))))
(fn pub area (params (s Shape)) (result Float) (block (match s (arm (pcon .Circle (bind r)) (binary * (binary * (float 3.14159) r) r)) (arm (pcon .Rect (bind w) (bind h)) (binary * w h)))))
(fn pub keys (params (m (Map k v))) (result (List k)) (where (k Comparable)) (block (let (ptuple (bind a) _ (bind c)) (call triple)) (pipe a first)))
